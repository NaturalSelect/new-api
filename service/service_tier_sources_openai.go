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
		table := tables[strings.TrimPrefix(id, "openai/")]
		result, notes := resolvePublicTierRates(model, []publicTierTable{table})
		warnings = append(warnings, notes...)
		if len(result) != 0 {
			rates[model] = result
		}
	}
	return rates, warnings, nil
}

// NOTE: Only text-token tables have these columns. Reject training, modality and conditional tables.
func openAITierColumns(cells []string) map[string]int {
	columns := make(map[string]int)
	for i, header := range cells {
		if strings.HasPrefix(header, "long context ") {
			continue
		}
		header = strings.TrimPrefix(header, "short context ")
		switch header {
		case "category", "model", "input", "output", "cached input", "30m write", "12h write":
			if _, duplicate := columns[header]; duplicate {
				return nil
			}
			columns[header] = i
		default:
			return nil
		}
	}
	for _, required := range []string{"model", "input", "output"} {
		if _, ok := columns[required]; !ok {
			return nil
		}
	}
	return columns
}

func parseOpenAITierPrices(markdown string) map[string]publicTierTable {
	tables := make(map[string]publicTierTable)
	var tier string
	var columns map[string]int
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
		model := strings.TrimSuffix(cells[columns["model"]], " (<272k context length)")
		model = strings.TrimSuffix(model, " (short context)")
		if !publicTierModel.MatchString(model) || strings.Contains(model, "/") {
			continue
		}
		price := func(column string) float64 {
			i, ok := columns[column]
			if !ok || cells[i] == "-" {
				return 0
			}
			value, ok := strings.CutPrefix(cells[i], "$")
			if !ok {
				return -1
			}
			return tierPrice(value)
		}
		if tables[model] == nil {
			tables[model] = make(publicTierTable)
		}
		tables[model].add(tier, publicTierPrices{
			input: price("input"), output: price("output"), read: price("cached input"),
			write: price("30m write"), longWrite: price("12h write"),
		})
	}
	return tables
}
