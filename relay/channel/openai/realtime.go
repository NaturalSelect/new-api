package openai

import (
	"cmp"
	"errors"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/tidwall/sjson"
)

type realtimeTiers struct {
	requested string
	effective string
}

type realtimeState struct {
	mu                 sync.Mutex
	info               *relaycommon.RelayInfo
	allowTier          bool
	billing            service.RealtimeBilling
	local              map[realtimeTiers]*dto.RealtimeUsage
	requestedSession   string
	initialSessionTier bool
	pendingTiers       []realtimeTiers
	responseTiers      map[string]realtimeTiers
}

func newRealtimeState(info *relaycommon.RelayInfo) *realtimeState {
	return &realtimeState{
		info: info,
		allowTier: info.ChannelOtherSettings.AllowServiceTier || info.ChannelSetting.PassThroughBodyEnabled ||
			model_setting.GetGlobalSettings().PassThroughRequestEnabled,
		local:         make(map[realtimeTiers]*dto.RealtimeUsage),
		responseTiers: make(map[string]realtimeTiers),
	}
}

func (s *realtimeState) process(message []byte, fromClient bool) ([]byte, error) {
	var event dto.RealtimeEvent
	if err := common.Unmarshal(message, &event); err != nil {
		return nil, err
	}
	if fromClient && !s.allowTier && (event.Type == dto.RealtimeEventTypeSessionUpdate || event.Type == dto.RealtimeEventTypeResponseCreate) {
		path := "session.service_tier"
		if event.Type == dto.RealtimeEventTypeResponseCreate {
			path = "response.service_tier"
		}
		for _, key := range []string{path, "service_tier"} {
			var err error
			message, err = sjson.DeleteBytes(message, key)
			if err != nil {
				return nil, err
			}
		}
	}

	// NOTE: Both directions share accounting state, but socket I/O must stay outside this lock.
	s.mu.Lock()
	defer s.mu.Unlock()
	info := s.info
	if fromClient {
		if event.Type == dto.RealtimeEventTypeSessionUpdate && event.Session != nil {
			if event.Session.Tools != nil {
				info.RealtimeTools = event.Session.Tools
			}
			if tier := cmp.Or(event.Session.ServiceTier, event.ServiceTier); tier != "" {
				s.requestedSession = ratio_setting.NormalizeServiceTier(tier)
			}
		}
		if event.Type == dto.RealtimeEventTypeResponseCreate {
			s.pendingTiers = append(s.pendingTiers, s.requestTiers(realtimeResponseTier(event)))
		}
		return message, s.countLocal(event, true)
	}

	info.SetFirstResponseTime()
	switch event.Type {
	case dto.RealtimeEventTypeSessionCreated, dto.RealtimeEventTypeSessionUpdated:
		if session := event.Session; session != nil {
			if tier := ratio_setting.NormalizeServiceTier(cmp.Or(session.ServiceTier, event.ServiceTier)); tier != "" {
				s.initialSessionTier = event.Type == dto.RealtimeEventTypeSessionCreated
				info.RecordOpenAIServiceTier(tier)
			}
			info.InputAudioFormat = common.GetStringIfEmpty(session.InputAudioFormat, info.InputAudioFormat)
			info.OutputAudioFormat = common.GetStringIfEmpty(session.OutputAudioFormat, info.OutputAudioFormat)
		}
		return message, nil
	case dto.RealtimeEventTypeError:
		s.takePendingTier()
		return message, nil
	case dto.RealtimeEventTypeResponseCreated:
		if event.Response != nil {
			tiers := s.takePendingTier()
			tiers.effective = provisionalResponseTier(realtimeResponseTier(event), tiers.effective)
			s.responseTiers[event.Response.ID] = tiers
		}
		return message, nil
	case dto.RealtimeEventTypeResponseDone:
		tiers := realtimeTiers{}
		if response := event.Response; response != nil {
			var ok bool
			tiers, ok = s.responseTiers[response.ID]
			if ok {
				delete(s.responseTiers, response.ID)
			} else if len(s.pendingTiers) > 0 || response.Usage != nil {
				tiers = s.takePendingTier()
			}
			tiers.effective = cmp.Or(realtimeResponseTier(event), tiers.effective)
			if response.Usage != nil {
				clear(s.local)
				sessionTier := info.UpstreamServiceTier
				info.UpstreamServiceTier = ""
				info.RecordOpenAIServiceTier(tiers.effective)
				err := s.billing.Consume(info, response.Usage, tiers.requested)
				info.UpstreamServiceTier = sessionTier
				return message, err
			}
		}
		if err := s.countLocal(event, true); err != nil {
			return nil, err
		}
		info.IsFirstRequest = false
		return message, s.flushLocal(tiers)
	default:
		return message, s.countLocal(event, false)
	}
}

func (s *realtimeState) requestTiers(override string) realtimeTiers {
	tiers := realtimeTiers{requested: cmp.Or(override, s.requestedSession), effective: s.info.UpstreamServiceTier}
	if s.allowTier {
		if s.initialSessionTier {
			tiers.effective = provisionalResponseTier(tiers.effective, s.requestedSession)
		}
		tiers.effective = cmp.Or(override, tiers.effective, s.requestedSession)
	}
	return tiers
}

// NOTE: The upstream assigns the response ID after response.create, before possibly out-of-order completions.
func (s *realtimeState) takePendingTier() realtimeTiers {
	if len(s.pendingTiers) == 0 {
		return s.requestTiers("")
	}
	tier := s.pendingTiers[0]
	s.pendingTiers = s.pendingTiers[1:]
	return tier
}

func realtimeResponseTier(event dto.RealtimeEvent) string {
	tier := event.ServiceTier
	if event.Response != nil {
		tier = cmp.Or(event.Response.ServiceTier, tier)
	}
	return ratio_setting.NormalizeServiceTier(tier)
}

func (s *realtimeState) countLocal(event dto.RealtimeEvent, input bool) error {
	text, audio, err := service.CountTokenRealtime(s.info, event, s.info.UpstreamModelName)
	if err != nil || text+audio == 0 {
		return err
	}
	tier := s.requestTiers("")
	usage := s.local[tier]
	if usage == nil {
		usage = &dto.RealtimeUsage{}
		s.local[tier] = usage
	}
	usage.TotalTokens += text + audio
	if input {
		usage.InputTokens += text + audio
		usage.InputTokenDetails.TextTokens += text
		usage.InputTokenDetails.AudioTokens += audio
	} else {
		usage.OutputTokens += text + audio
		usage.OutputTokenDetails.TextTokens += text
		usage.OutputTokenDetails.AudioTokens += audio
	}
	return nil
}

// NOTE: A late session update must not reprice local estimates when upstream omits usage.
func (s *realtimeState) flushLocal(responseTier realtimeTiers) error {
	sessionTier := s.info.UpstreamServiceTier
	defer func() { s.info.UpstreamServiceTier = sessionTier }()
	var err error
	for tier, usage := range s.local {
		delete(s.local, tier)
		s.info.UpstreamServiceTier = tier.effective
		s.info.RecordOpenAIServiceTier(responseTier.effective)
		// NOTE: A failed reservation must not drop the remaining usage from settlement.
		err = errors.Join(err, s.billing.Consume(s.info, usage, cmp.Or(responseTier.requested, tier.requested)))
	}
	return err
}
