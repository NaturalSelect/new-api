package dto

import "github.com/QuantumNous/new-api/types"

type DeepSeekFetchRequest struct {
	BaseRequest
	URL string `json:"url"`
}

type DeepSeekSearchRequest struct {
	BaseRequest
	Query            string `json:"query"`
	OriginalQuestion string `json:"ori_question,omitempty"`
}

func (r *DeepSeekSearchRequest) GetTokenCountMeta() *types.TokenCountMeta {
	return &types.TokenCountMeta{CombineText: r.Query + "\n" + r.OriginalQuestion}
}
