package common

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/QuantumNous/new-api/pkg/trafficcapture"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	responsesSocketCreateType    = "response.create"
	responsesSocketCompletedType = "response.completed"
	responsesSocketErrorType     = "error"
)

type ResponsesSocketContinuation struct {
	PreviousResponseID string
	NewInput           json.RawMessage
}

// ResponsesSocketCapture carries the traffic capture of one socket turn through the relay chain.
// NOTE: The capture middleware leaves Meta and Client here instead of storing the record, because the socket session still writes frames after the chain returns.
type ResponsesSocketCapture struct {
	Session *trafficcapture.Session
	Socket  *trafficcapture.ClientSocketRecorder
	// Meta stays nil when the request never reached the capture middleware.
	Meta   *trafficcapture.RecordMeta
	Client trafficcapture.ClientInput
}

// ResponsesSocketTurn is one response.create frame of a client Responses WebSocket session.
type ResponsesSocketTurn struct {
	// StreamID is empty for the default lane.
	StreamID string
	// Generate stays nil when the client omitted it, so an explicit false survives.
	Generate     *bool
	Upstream     *ResponsesUpstreamSocket
	Continuation *ResponsesSocketContinuation
	// Capture is nil while traffic capture is off.
	Capture              *ResponsesSocketCapture
	HandshakeTokenID     int
	HandshakeDataMasking bool
	NewItemCount         int
}

type responsesSocketTurnKey struct{}

func AttachResponsesSocketTurn(ctx context.Context, turn *ResponsesSocketTurn) context.Context {
	return context.WithValue(ctx, responsesSocketTurnKey{}, turn)
}

// GetResponsesSocketTurn returns nil for requests that did not come from a Responses WebSocket session.
func GetResponsesSocketTurn(ctx context.Context) *ResponsesSocketTurn {
	turn, _ := ctx.Value(responsesSocketTurnKey{}).(*ResponsesSocketTurn)
	return turn
}

// ParseResponsesSocketCreate splits a client response.create frame into the turn envelope and the
// equivalent streaming POST /v1/responses body.
func ParseResponsesSocketCreate(frame []byte, upstream *ResponsesUpstreamSocket) (*ResponsesSocketTurn, []byte, error) {
	if !gjson.ValidBytes(frame) {
		return nil, nil, errors.New("frame is not valid JSON")
	}
	if frameType := gjson.GetBytes(frame, "type").String(); frameType != responsesSocketCreateType {
		return nil, nil, errors.New("unsupported frame type, expected " + responsesSocketCreateType)
	}
	if gjson.GetBytes(frame, "background").Bool() {
		return nil, nil, errors.New("background mode is not supported over WebSocket")
	}

	turn := &ResponsesSocketTurn{
		StreamID: gjson.GetBytes(frame, "stream_id").String(),
		Upstream: upstream,
	}
	if generate := gjson.GetBytes(frame, "generate"); generate.Exists() {
		value := generate.Bool()
		turn.Generate = &value
	}

	body := frame
	var err error
	for _, field := range []string{"type", "stream_id", "generate"} {
		if body, err = sjson.DeleteBytes(body, field); err != nil {
			return nil, nil, err
		}
	}
	if body, err = sjson.SetBytes(body, "stream", true); err != nil {
		return nil, nil, err
	}
	return turn, body, nil
}

// BuildCreateFrame is the inverse of ParseResponsesSocketCreate: it turns the converted HTTP body into the
// frame sent over an upstream WebSocket.
func (t *ResponsesSocketTurn) BuildCreateFrame(httpBody []byte) ([]byte, error) {
	frame := httpBody
	var err error
	for _, field := range []string{"stream", "stream_options"} {
		if frame, err = sjson.DeleteBytes(frame, field); err != nil {
			return nil, err
		}
	}
	if frame, err = sjson.SetBytes(frame, "type", responsesSocketCreateType); err != nil {
		return nil, err
	}
	if t.StreamID != "" {
		if frame, err = sjson.SetBytes(frame, "stream_id", t.StreamID); err != nil {
			return nil, err
		}
	}
	if t.Generate != nil {
		if frame, err = sjson.SetBytes(frame, "generate", *t.Generate); err != nil {
			return nil, err
		}
	}
	return frame, nil
}

func (t *ResponsesSocketTurn) BuildFrameFor(conn *ResponsesUpstreamConn, httpBody []byte) (frame []byte, incremental bool, err error) {
	frame, err = t.BuildCreateFrame(httpBody)
	if err != nil {
		return nil, false, err
	}
	if t.Continuation == nil || len(t.Continuation.NewInput) == 0 || !conn.HoldsResponse(t.Continuation.PreviousResponseID) {
		return frame, false, nil
	}
	if frame, err = sjson.SetRawBytes(frame, "input", t.Continuation.NewInput); err != nil {
		return nil, false, err
	}
	if frame, err = sjson.SetBytes(frame, "previous_response_id", t.Continuation.PreviousResponseID); err != nil {
		return nil, false, err
	}
	return frame, true, nil
}

func (t *ResponsesSocketTurn) Continues() bool {
	return t != nil && t.Continuation != nil
}

// IsWarmup reports whether the client asked to prepare the request without generating a response.
func (t *ResponsesSocketTurn) IsWarmup() bool {
	return t.Generate != nil && !*t.Generate
}

// TagEvent adds the turn's stream_id to an event that does not carry one yet.
func (t *ResponsesSocketTurn) TagEvent(event []byte) []byte {
	if t.StreamID == "" || gjson.GetBytes(event, "stream_id").Exists() {
		return event
	}
	tagged, err := sjson.SetBytes(event, "stream_id", t.StreamID)
	if err != nil {
		return event
	}
	return tagged
}

// NewResponsesSocketErrorEvent builds the frame that reports a request-level failure; errorObject is the raw JSON error.
func NewResponsesSocketErrorEvent(status int, errorObject []byte, streamID string) []byte {
	event, _ := sjson.SetBytes([]byte(`{}`), "type", responsesSocketErrorType)
	event, _ = sjson.SetBytes(event, "status", status)
	event, _ = sjson.SetRawBytes(event, "error", errorObject)
	if streamID != "" {
		event, _ = sjson.SetBytes(event, "stream_id", streamID)
	}
	return event
}

// ParseResponsesSocketErrorEvent reports whether frame is an error event and extracts its HTTP-style status and raw error object.
func ParseResponsesSocketErrorEvent(frame []byte) (status int, errorObject []byte, ok bool) {
	if gjson.GetBytes(frame, "type").String() != responsesSocketErrorType {
		return 0, nil, false
	}
	status = int(gjson.GetBytes(frame, "status").Int())
	if status < http.StatusBadRequest || status > 599 {
		status = http.StatusInternalServerError
	}
	errorObject = []byte(gjson.GetBytes(frame, "error").Raw)
	if len(errorObject) == 0 {
		errorObject = []byte(`{}`)
	}
	return status, errorObject, true
}

// IsResponsesSocketTerminalEvent reports whether event ends a turn.
func IsResponsesSocketTerminalEvent(event []byte) bool {
	switch gjson.GetBytes(event, "type").String() {
	case responsesSocketCompletedType, "response.failed", "response.incomplete", responsesSocketErrorType:
		return true
	}
	return false
}

func ParseResponsesSocketCompletedEvent(event []byte) (responseID string, ok bool) {
	if gjson.GetBytes(event, "type").String() != responsesSocketCompletedType {
		return "", false
	}
	responseID = gjson.GetBytes(event, "response.id").String()
	return responseID, responseID != ""
}
