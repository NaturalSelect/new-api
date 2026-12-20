package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/bytedance/gopkg/util/gopool"
)

type ServiceTierSchedule struct {
	ServiceTierSource
	IntervalHours int               `json:"interval_hours"`
	Pairs         []ServiceTierPair `json:"pairs"`
}

type ServiceTierSync struct {
	Rates    ratio_setting.ServiceTierRules `json:"rates"`
	Schedule *ServiceTierSchedule           `json:"schedule"`
}

type savedTierSync struct {
	ServiceTierSync
	NextRun int64 `json:"next_run,omitempty"`
}

type ServiceTierSyncUpdate struct {
	Rates    ratio_setting.ServiceTierRules `json:"rates"`
	Remove   []ServiceTierPair              `json:"remove"`
	Schedule json.RawMessage                `json:"schedule"`
}

var tierSyncMu sync.Mutex
var tierSyncOnce sync.Once

func tierSyncRaw() string {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return common.OptionMap[ratio_setting.ServiceTierSyncOption]
}

func loadTierSync(raw string) (savedTierSync, error) {
	var state savedTierSync
	if raw == "" {
		state.Rates = make(ratio_setting.ServiceTierRules)
		return state, nil
	}
	if err := common.UnmarshalJsonStr(raw, &state); err != nil || state.Rates == nil {
		return state, errors.New("invalid stored service tier sync configuration")
	}
	return state, nil
}

func GetServiceTierSync() (ServiceTierSync, error) {
	state, err := loadTierSync(tierSyncRaw())
	return state.ServiceTierSync, err
}

func (state *savedTierSync) save(previous string) error {
	data, err := common.Marshal(state)
	if err != nil {
		return err
	}
	if string(data) == previous {
		return nil
	}
	return model.SaveServiceTierSync(previous, string(data))
}

func (state *savedTierSync) setSchedule(raw json.RawMessage, now time.Time) error {
	var plan *ServiceTierSchedule
	if err := common.Unmarshal(raw, &plan); err != nil {
		return err
	}
	state.Schedule = plan
	state.NextRun = 0
	if plan == nil {
		return nil
	}
	if err := plan.validate(); err != nil {
		return err
	}
	if plan.IntervalHours < 1 || plan.IntervalHours > 168 || len(plan.Pairs) == 0 {
		return errors.New("select model tiers and a sync interval of 1 to 168 hours")
	}
	seen := make(map[ServiceTierPair]bool)
	local := ratio_setting.CurrentServiceTierRates()
	for i := range plan.Pairs {
		pair := &plan.Pairs[i]
		if err := pair.normalize(); err != nil {
			return err
		}
		if _, manual := local.ConfiguredRate(pair.Model, pair.Tier); manual || seen[*pair] || state.Rates[pair.Model][pair.Tier].Input == 0 {
			return fmt.Errorf("select an imported, unprotected tier once: %s/%s", pair.Model, pair.Tier)
		}
		seen[*pair] = true
	}
	if plan.Source == "newapi" {
		if _, err := model.GetChannelById(plan.ChannelID, false); err != nil {
			return err
		}
	}
	state.NextRun = plan.nextRun(now)
	return nil
}

func (plan *ServiceTierSchedule) models() []string {
	models := make([]string, 0, len(plan.Pairs))
	for _, pair := range plan.Pairs {
		models = append(models, pair.Model)
	}
	slices.Sort(models)
	return slices.Compact(models)
}

func (plan *ServiceTierSchedule) nextRun(now time.Time) int64 {
	return now.Add(time.Duration(plan.IntervalHours) * time.Hour).Unix()
}

func ApplyServiceTierSync(update ServiceTierSyncUpdate) (ServiceTierSync, error) {
	tierSyncMu.Lock()
	defer tierSyncMu.Unlock()
	previous := tierSyncRaw()
	state, err := loadTierSync(previous)
	if err != nil {
		return ServiceTierSync{}, err
	}
	if len(update.Rates) == 0 && len(update.Remove) == 0 && update.Schedule == nil {
		return ServiceTierSync{}, errors.New("empty service tier sync update")
	}
	rules, err := update.Rates.ExactRules()
	if err != nil {
		return ServiceTierSync{}, err
	}
	local := ratio_setting.CurrentServiceTierRates()
	for name, tiers := range rules {
		if state.Rates[name] == nil {
			state.Rates[name] = make(map[string]ratio_setting.ServiceTierRate)
		}
		for tier, rate := range tiers {
			if _, manual := local.ConfiguredRate(name, tier); manual {
				return ServiceTierSync{}, fmt.Errorf("manual service tier rule protects %s/%s", name, tier)
			}
			state.Rates[name][tier] = rate
		}
	}
	for _, pair := range update.Remove {
		if err := pair.normalize(); err != nil {
			return ServiceTierSync{}, err
		}
		if rules[pair.Model][pair.Tier].Input != 0 {
			return ServiceTierSync{}, errors.New("cannot import and remove the same tier")
		}
		delete(state.Rates[pair.Model], pair.Tier)
		if len(state.Rates[pair.Model]) == 0 {
			delete(state.Rates, pair.Model)
		}
	}
	if update.Schedule != nil {
		if err := state.setSchedule(update.Schedule, time.Now()); err != nil {
			return ServiceTierSync{}, err
		}
	} else if plan := state.Schedule; plan != nil && len(update.Remove) > 0 {
		plan.Pairs = slices.DeleteFunc(plan.Pairs, func(pair ServiceTierPair) bool { return state.Rates[pair.Model][pair.Tier].Input == 0 })
		if len(plan.Pairs) == 0 {
			state.Schedule = nil
			state.NextRun = 0
		}
	}
	return state.ServiceTierSync, state.save(previous)
}

func runServiceTierSync(ctx context.Context, now time.Time) error {
	previous := tierSyncRaw()
	state, err := loadTierSync(previous)
	if err != nil || state.Schedule == nil || now.Unix() < state.NextRun {
		return err
	}
	plan := state.Schedule
	models := plan.models()
	batches := [][]string{models}
	if plan.Source == "openrouter" {
		batches = slices.Collect(slices.Chunk(models, maxTierSyncModels))
	}
	rates := make(ratio_setting.ServiceTierRules, len(models))
	var syncErrs []error
	for i, batch := range batches {
		if i > 0 && tierSyncRaw() != previous {
			return nil
		}
		fetched, warnings, err := plan.fetch(ctx, batch)
		if err := ctx.Err(); err != nil {
			return err
		}
		for _, warning := range warnings {
			logger.LogWarn(ctx, "service tier sync: "+warning)
		}
		if err != nil {
			syncErrs = append(syncErrs, fmt.Errorf("%s batch %d/%d: %w", plan.Source, i+1, len(batches), err))
			continue
		}
		maps.Copy(rates, fetched)
	}
	// NOTE: Never hold the writer lock across upstream I/O or restore an edited plan.
	tierSyncMu.Lock()
	defer tierSyncMu.Unlock()
	if tierSyncRaw() != previous {
		return nil
	}
	local := ratio_setting.CurrentServiceTierRates()
	for _, pair := range plan.Pairs {
		rate, found := rates[pair.Model][pair.Tier]
		if !found || state.Rates[pair.Model][pair.Tier].Input == 0 {
			continue
		}
		if _, manual := local.ConfiguredRate(pair.Model, pair.Tier); !manual {
			state.Rates[pair.Model][pair.Tier] = rate
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	state.NextRun = plan.nextRun(now)
	if err := state.save(previous); err != nil {
		syncErrs = append(syncErrs, err)
	}
	return errors.Join(syncErrs...)
}

func StartServiceTierSyncTask() {
	if !common.IsMasterNode {
		return
	}
	tierSyncOnce.Do(func() {
		gopool.Go(func() {
			ctx := context.Background()
			for {
				if err := runServiceTierSync(ctx, time.Now()); err != nil {
					logger.LogWarn(ctx, "service tier sync: "+err.Error())
				}
				time.Sleep(time.Minute)
			}
		})
	})
}
