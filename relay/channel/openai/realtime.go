package openai

import (
	"cmp"
	"errors"
	"slices"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

type realtimeTiers struct {
	requested string
	effective string
}

type realtimeTurn struct {
	eventID string
	tiers   realtimeTiers
	local   dto.RealtimeUsage
}

type realtimeState struct {
	mu                 sync.Mutex
	info               *relaycommon.RelayInfo
	allowTier          bool
	billing            service.RealtimeBilling
	requestedSession   string
	initialSessionTier bool
	unassigned         map[realtimeTiers]*dto.RealtimeUsage
	pending            []*realtimeTurn
	active             map[string]*realtimeTurn
}

func newRealtimeState(info *relaycommon.RelayInfo) *realtimeState {
	return &realtimeState{
		info:             info,
		allowTier:        info.AllowsServiceTier(),
		requestedSession: info.UpstreamServiceTier,
		unassigned:       make(map[realtimeTiers]*dto.RealtimeUsage),
		active:           make(map[string]*realtimeTurn),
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
				next := ratio_setting.NormalizeServiceTier(tier)
				if s.allowTier && next != s.requestedSession && !s.initialSessionTier {
					info.UpstreamServiceTier = ""
				}
				s.requestedSession = next
			}
		}
		if event.Type == dto.RealtimeEventTypeResponseCreate {
			turn := s.newTurn(realtimeResponseTier(event))
			turn.eventID = event.EventId
			s.pending = append(s.pending, turn)
		}
		return message, s.countLocal(event, true, nil)
	}

	info.SetFirstResponseTime()
	id := event.ResponseID
	if event.Response != nil {
		id = cmp.Or(event.Response.ID, id)
	}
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
	case dto.RealtimeEventTypeError:
		// NOTE: Only error.event_id refers to the client event; the outer ID belongs to the server.
		s.rejectPending(gjson.GetBytes(message, "error.event_id").Str)
	case dto.RealtimeEventTypeResponseCreated:
		turn := s.responseTurn(id)
		turn.tiers.effective = provisionalResponseTier(realtimeResponseTier(event), turn.tiers.effective)
	case dto.RealtimeEventTypeResponseDone:
		return message, s.finishResponse(id, event, message)
	case dto.RealtimeEventConversationItemCreated:
		var turn *realtimeTurn
		if len(s.pending) > 0 {
			turn = s.pending[0]
		}
		return message, s.countLocal(event, true, turn)
	default:
		return message, s.countLocal(event, false, nil)
	}
	return message, nil
}

// NOTE: A standard placeholder before completion is not confirmation of a downgrade.
func provisionalResponseTier(reported, forwarded string) string {
	tier := ratio_setting.NormalizeServiceTier(reported)
	switch tier {
	case "":
		return forwarded
	case "default", "standard":
		if forwarded != "" && forwarded != "auto" {
			return forwarded
		}
	}
	return tier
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

func (s *realtimeState) sessionUsage(tiers realtimeTiers) *dto.RealtimeUsage {
	if s.unassigned[tiers] == nil {
		s.unassigned[tiers] = &dto.RealtimeUsage{}
	}
	return s.unassigned[tiers]
}

func (s *realtimeState) newTurn(override string) *realtimeTurn {
	turn := &realtimeTurn{tiers: s.requestTiers(override)}
	for _, usage := range s.unassigned {
		turn.local.Add(usage)
	}
	clear(s.unassigned)
	return turn
}

func (s *realtimeState) rejectPending(eventID string) {
	if eventID == "" {
		return
	}
	for i, turn := range s.pending {
		if turn.eventID != eventID {
			continue
		}
		s.pending = slices.Delete(s.pending, i, i+1)
		if turn.local.TotalTokens > 0 {
			s.sessionUsage(turn.tiers).Add(&turn.local)
		}
		return
	}
}

// NOTE: Creation is ordered, but responses can finish out of order, even within one tier.
func (s *realtimeState) takeTurn() *realtimeTurn {
	if len(s.pending) == 0 {
		return s.newTurn("")
	}
	turn := s.pending[0]
	s.pending = s.pending[1:]
	return turn
}

func (s *realtimeState) responseTurn(id string) *realtimeTurn {
	if s.active[id] == nil {
		s.active[id] = s.takeTurn()
	}
	return s.active[id]
}

func (s *realtimeState) onlyResponseID() string {
	if len(s.active) == 1 {
		for id := range s.active {
			return id
		}
	}
	return ""
}

func realtimeResponseUsage(response *dto.RealtimeResponse, message []byte) *dto.RealtimeUsage {
	if response == nil || response.Usage == nil {
		return nil
	}
	u := response.Usage
	if input, output := u.BillableTokenCounts(); input > 0 || output > 0 {
		return u
	}
	if u.TotalTokens != 0 || u.InputTokens != 0 || u.OutputTokens != 0 {
		return nil
	}
	// NOTE: Missing and null counts also decode to zero. Require an explicit zero total or both input and output.
	raw := gjson.GetBytes(message, "response.usage")
	if raw.Get("total_tokens").Type == gjson.Number ||
		(raw.Get("input_tokens").Type == gjson.Number && raw.Get("output_tokens").Type == gjson.Number) {
		return u
	}
	return nil
}

func (s *realtimeState) finishResponse(id string, event dto.RealtimeEvent, message []byte) error {
	id = cmp.Or(id, s.onlyResponseID())
	reported := realtimeResponseTier(event)
	usage := realtimeResponseUsage(event.Response, message)
	defer func() { s.info.IsFirstRequest = false }()
	if s.active[id] == nil && len(s.pending) == 0 && reported == "" && usage == nil {
		if err := s.countLocal(event, true, nil); err != nil {
			return err
		}
		return s.flushUnassigned()
	}
	turn := s.responseTurn(id)
	delete(s.active, id)
	turn.tiers.effective = cmp.Or(reported, turn.tiers.effective)
	if usage != nil {
		return s.consume(turn.tiers, usage)
	}
	if err := s.countLocal(event, true, turn); err != nil {
		return err
	}
	return s.consume(turn.tiers, &turn.local)
}

func realtimeResponseTier(event dto.RealtimeEvent) string {
	tier := event.ServiceTier
	if event.Response != nil {
		tier = cmp.Or(event.Response.ServiceTier, tier)
	}
	return ratio_setting.NormalizeServiceTier(tier)
}

func (s *realtimeState) countLocal(event dto.RealtimeEvent, input bool, turn *realtimeTurn) error {
	text, audio, err := service.CountTokenRealtime(s.info, event, s.info.UpstreamModelName)
	if err != nil || text+audio == 0 {
		return err
	}
	if !input {
		if id := cmp.Or(event.ResponseID, s.onlyResponseID()); id != "" || s.active[""] != nil {
			turn = s.responseTurn(id)
		} else if len(s.pending) == 1 {
			turn = s.pending[0]
		}
	}
	var usage *dto.RealtimeUsage
	if turn != nil {
		usage = &turn.local
	} else {
		usage = s.sessionUsage(s.requestTiers(""))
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

func (s *realtimeState) consume(tiers realtimeTiers, usage *dto.RealtimeUsage) error {
	sessionTier := s.info.UpstreamServiceTier
	defer func() { s.info.UpstreamServiceTier = sessionTier }()
	s.info.UpstreamServiceTier = tiers.effective
	return s.billing.Consume(s.info, usage, tiers.requested)
}

func (s *realtimeState) flushUnassigned() error {
	var err error
	for tiers, usage := range s.unassigned {
		err = errors.Join(err, s.consume(tiers, usage))
	}
	clear(s.unassigned)
	return err
}

func (s *realtimeState) flushLocal() error {
	// NOTE: A failed reservation must not drop the remaining usage from settlement.
	err := s.flushUnassigned()
	for _, turn := range s.pending {
		err = errors.Join(err, s.consume(turn.tiers, &turn.local))
	}
	s.pending = nil
	for _, turn := range s.active {
		err = errors.Join(err, s.consume(turn.tiers, &turn.local))
	}
	clear(s.active)
	return err
}
