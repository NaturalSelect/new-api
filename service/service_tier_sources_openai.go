package service

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

func fetchOpenAITierRates(ctx context.Context, client *http.Client, selected map[string]string) (map[string]publicTierRates, []string, error) {
	data, err := readTierData(ctx, client, openAITierPricingURL, 2<<20)
	if err != nil {
		return nil, nil, fmt.Errorf("OpenAI pricing: %w", err)
	}
	tables := parseOpenAITierPrices(string(data))
	if len(tables) == 0 {
		return nil, nil, fmt.Errorf("no recognized OpenAI token price tables")
	}
	rates := make(map[string]publicTierRates)
	var warnings []string
	for model, id := range selected {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		result, notes := resolvePublicTierRates(model, tables[strings.TrimPrefix(id, "openai/")])
		warnings = append(warnings, notes...)
		if len(result) != 0 {
			rates[model] = result
		}
	}
	return rates, warnings, nil
}

const (
	openAIShortContext = iota
	openAILongContext
	openAIContextCount
)

type openAITierHeader struct {
	model  int
	prices [openAIContextCount]map[string]int
}

// NOTE: Reject training, modality and conditional tables.
func openAITierColumns(cells []string) *openAITierHeader {
	columns := &openAITierHeader{model: -1}
	for i, header := range cells {
		switch header {
		case "category":
			if i != 0 {
				return nil
			}
			continue
		case "model":
			if columns.model != -1 {
				return nil
			}
			columns.model = i
			continue
		}
		scope := openAIShortContext
		if name, long := strings.CutPrefix(header, "long context "); long {
			scope, header = openAILongContext, name
		} else {
			header = strings.TrimPrefix(header, "short context ")
		}
		switch header {
		case "input", "output", "cached input", "30m write", "12h write":
			if columns.prices[scope] == nil {
				columns.prices[scope] = make(map[string]int)
			}
			if _, duplicate := columns.prices[scope][header]; duplicate {
				return nil
			}
			columns.prices[scope][header] = i
		default:
			return nil
		}
	}
	if columns.model < 0 {
		return nil
	}
	for _, group := range columns.prices {
		if group == nil {
			continue
		}
		if _, ok := group["input"]; !ok {
			return nil
		}
		if _, ok := group["output"]; !ok {
			return nil
		}
	}
	return columns
}

func openAIContextPrices(cells []string, columns map[string]int) publicTierPrices {
	price := func(column string) tierAmount {
		i, ok := columns[column]
		if !ok || cells[i] == "-" {
			return ""
		}
		value, ok := strings.CutPrefix(cells[i], "$")
		if !ok || value == "" || value == "-" {
			return invalidTierAmount
		}
		return tierPrice(value)
	}
	return publicTierPrices{
		input: price("input"), output: price("output"), read: price("cached input"),
		write: price("30m write"), longWrite: price("12h write"),
	}
}

func parseOpenAITierPrices(markdown string) map[string][]publicTierTable {
	tables := make(map[string][]publicTierTable)
	var tier string
	var columns *openAITierHeader
	var width int
	for raw := range strings.Lines(markdown) {
		line := strings.ToLower(strings.TrimSpace(raw))
		if line == "" {
			columns = nil
			continue
		}
		if !strings.HasPrefix(line, "|") {
			columns = nil
			// NOTE: The Batch section contains distinct #### Batch and #### Flex tables.
			heading := strings.TrimSpace(strings.TrimLeft(line, "#"))
			switch name := strings.TrimSuffix(heading, " pricing data"); name {
			case "standard", "fast", "priority", "flex", "ultrafast":
				tier = name
			case "grouped pricing table data", "pricing table data":
				// NOTE: Specialized models use a standalone speed label above this heading.
			default:
				tier = ""
				if strings.HasSuffix(heading, " pricing data") && name != "batch" && name != "auto" && name != "default" {
					tier = ratio_setting.NormalizeServiceTier(name)
				}
			}
			continue
		}
		if tier == "" {
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		if cells[0] == "model" || cells[0] == "category" {
			columns, width = openAITierColumns(cells), len(cells)
			continue
		}
		if columns == nil || len(cells) != width {
			continue
		}
		model, longRow := strings.CutSuffix(cells[columns.model], " (long context)")
		if !longRow {
			model, longRow = strings.CutSuffix(model, " (>272k context length)")
			model = strings.TrimSuffix(model, " (<272k context length)")
			model = strings.TrimSuffix(model, " (short context)")
		}
		if !publicTierModel.MatchString(model) || strings.Contains(model, "/") {
			continue
		}
		for scope, group := range columns.prices {
			if group == nil {
				continue
			}
			// NOTE: Grouped tables put context on the model row instead of the columns.
			if longRow && scope == openAIShortContext {
				if columns.prices[openAILongContext] != nil {
					continue
				}
				scope = openAILongContext
			}
			price := openAIContextPrices(cells, group)
			if price == (publicTierPrices{}) {
				continue
			}
			if tables[model] == nil {
				tables[model] = make([]publicTierTable, openAIContextCount)
			}
			if tables[model][scope] == nil {
				tables[model][scope] = make(publicTierTable)
			}
			tables[model][scope].add(tier, price)
		}
	}
	return tables
}
