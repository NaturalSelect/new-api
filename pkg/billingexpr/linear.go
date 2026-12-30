package billingexpr

import (
	"slices"

	"github.com/expr-lang/expr/ast"
)

// NOTE: Only the original program selects a branch. A label must identify its prices uniquely.
type linearPricing struct {
	branches map[string]UnitPrices
	wrapped  bool
}

func analyzePricing(node ast.Node) linearPricing {
	pricing := linearPricing{branches: make(map[string]UnitPrices)}
	for {
		product, ok := node.(*ast.BinaryNode)
		if !ok || product.Operator != "*" {
			break
		}
		if isRuleFactor(product.Right, product.Left) {
			node = product.Left
		} else if isRuleFactor(product.Left, product.Right) {
			node = product.Right
		} else {
			break
		}
		pricing.wrapped = true
	}
	if !pricing.addBranch(node, false) {
		return linearPricing{}
	}
	return pricing
}

func isRuleFactor(node, base ast.Node) bool {
	if _, literal := literalPrice(node); literal {
		switch base.(type) {
		case *ast.CallNode, *ast.ConditionalNode:
			return true
		}
	}
	rule, ok := node.(*ast.ConditionalNode)
	if !ok {
		return false
	}
	_, a := literalPrice(rule.Exp1)
	_, b := literalPrice(rule.Exp2)
	return a && b && ast.Find(rule.Cond, func(n ast.Node) bool {
		id, ok := n.(*ast.IdentifierNode)
		return ok && id.Value == "tier"
	}) == nil
}

func (p linearPricing) addBranch(node ast.Node, needsLabel bool) bool {
	if cond, ok := node.(*ast.ConditionalNode); ok {
		return p.addBranch(cond.Exp1, true) && p.addBranch(cond.Exp2, true)
	}
	label := ""
	if call, ok := node.(*ast.CallNode); ok && len(call.Arguments) == 2 {
		fn, named := call.Callee.(*ast.IdentifierNode)
		name, literal := call.Arguments[0].(*ast.StringNode)
		if !named || fn.Value != "tier" || !literal {
			return false
		}
		label, node = name.Value, call.Arguments[1]
	}
	if needsLabel && label == "" {
		return false
	}
	if _, duplicate := p.branches[label]; duplicate {
		return false
	}
	prices := UnitPrices{Tokens: make(map[string]float64)}
	if !prices.addLinearTerms(node, 1) {
		prices = UnitPrices{}
	}
	p.branches[label] = prices
	return true
}

func literalPrice(node ast.Node) (float64, bool) {
	switch n := node.(type) {
	case *ast.IntegerNode:
		return float64(n.Value), n.Value >= 0
	case *ast.FloatNode:
		return n.Value, n.Value >= 0 && isFinite(n.Value)
	}
	return 0, false
}

func (prices *UnitPrices) addLinearTerms(node ast.Node, scale float64) bool {
	if value, ok := literalPrice(node); ok {
		prices.Request += value * scale
		return isFinite(prices.Request)
	}
	switch n := node.(type) {
	case *ast.IdentifierNode:
		if slices.Contains(pricedVars, n.Value) {
			prices.Tokens[n.Value] += scale
			return isFinite(prices.Tokens[n.Value])
		}
	case *ast.BinaryNode:
		switch n.Operator {
		case "+":
			return prices.addLinearTerms(n.Left, scale) && prices.addLinearTerms(n.Right, scale)
		case "*":
			if value, ok := literalPrice(n.Right); ok {
				return prices.addLinearTerms(n.Left, scale*value)
			}
			if value, ok := literalPrice(n.Left); ok {
				return prices.addLinearTerms(n.Right, scale*value)
			}
		}
	}
	return false
}
