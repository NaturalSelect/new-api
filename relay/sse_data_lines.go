package relay

import "bytes"

// sseDataLines splits written bytes into server-sent event lines and hands the payload of every data line to a handler.
type sseDataLines struct {
	pending []byte
}

func (s *sseDataLines) write(p []byte, handlePayload func(payload []byte)) {
	s.pending = append(s.pending, p...)
	for {
		end := bytes.IndexByte(s.pending, '\n')
		if end < 0 {
			return
		}
		handleSSEDataLine(s.pending[:end], handlePayload)
		s.pending = s.pending[end+1:]
	}
}

// flush handles a last line that was not ended by a newline.
func (s *sseDataLines) flush(handlePayload func(payload []byte)) {
	if len(s.pending) > 0 {
		handleSSEDataLine(s.pending, handlePayload)
		s.pending = nil
	}
}

func handleSSEDataLine(line []byte, handlePayload func(payload []byte)) {
	line = bytes.TrimSuffix(line, []byte("\r"))
	payload, ok := bytes.CutPrefix(line, []byte("data:"))
	if !ok {
		return
	}
	payload = bytes.TrimSpace(payload)
	if len(payload) == 0 || string(payload) == "[DONE]" {
		return
	}
	handlePayload(payload)
}
