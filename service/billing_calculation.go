package service

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/shopspring/decimal"
)

type billingCalculation struct {
	Parts          []billingexpr.BillingPart `json:"parts,omitempty"`
	GroupRatio     float64                   `json:"group_ratio"`
	QuotaPerUnit   float64                   `json:"quota_per_unit"`
	FeesQuota      float64                   `json:"fees_quota,omitempty"`
	OtherRatio     float64                   `json:"other_ratio,omitempty"`
	FallbackQuota  *int                      `json:"fallback_quota,omitempty"`
	UnroundedQuota float64                   `json:"unrounded_quota"`
}

func standardCalculation(price types.PriceData) billingCalculation {
	return billingCalculation{GroupRatio: price.GroupRatioInfo.GroupRatio, QuotaPerUnit: common.QuotaPerUnit}
}

// NOTE: Capture the same counts and weights used for the charge, before Effective folds in tier and speed.
type tokenCharges struct {
	part                       billingexpr.BillingPart
	pricing                    relaycommon.TokenPricing
	modelRatio                 float64
	inputPricePerMillion       decimal.Decimal
	input, output, read, write decimal.Decimal
}

func newTokenCharges(price types.PriceData, pricing relaycommon.TokenPricing) tokenCharges {
	return tokenCharges{
		part:                 billingexpr.BillingPart{Multiplier: pricing.Speed},
		pricing:              pricing,
		modelRatio:           price.ModelRatio,
		inputPricePerMillion: decimal.NewFromFloat(price.ModelRatio).Shift(6).Div(decimal.NewFromFloat(common.QuotaPerUnit)),
	}
}

func (charges *tokenCharges) add(key string, tokens int, weight decimal.Decimal) {
	if tokens == 0 {
		return
	}
	tier := charges.pricing.Tier
	amount := decimal.NewFromInt(int64(tokens)).Mul(weight)
	var ratio float64
	switch key {
	case "c", "ao", "img_o":
		charges.output = charges.output.Add(amount)
		ratio = tier.Output
	case "cr":
		charges.read = charges.read.Add(amount)
		ratio = tier.CacheRead
	case "cc", "cc5m", "cc1h":
		charges.write = charges.write.Add(amount)
		ratio = tier.CacheWrite
	default:
		charges.input = charges.input.Add(amount)
		ratio = tier.Input
	}
	charges.part.Terms = append(charges.part.Terms, billingexpr.BillingTerm{
		Key: key, Tokens: float64(tokens),
		Price: charges.inputPricePerMillion.Mul(weight).InexactFloat64(), Ratio: ratio,
	})
}

func (charges *tokenCharges) quota() decimal.Decimal {
	return charges.pricing.TokenQuota(charges.modelRatio, charges.input, charges.output, charges.read, charges.write)
}
