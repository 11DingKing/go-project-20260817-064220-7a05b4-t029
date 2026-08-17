// Package pricing computes per-gram listed prices, work fees and selling prices
// from the daily gold benchmark, tax policy, store floating coefficients and
// weight-tier mark-ups.
package pricing

import (
	"math"

	"goldpricer/internal/model"
)

// Engine is the immutable pricing calculator for a day's policy.
type Engine struct {
	price model.GoldPriceParams
	tax   model.TaxPolicy
}

// NewEngine builds an engine from a price config.
func NewEngine(pc model.PriceConfig) Engine {
	return Engine{price: pc.Price, tax: pc.Tax}
}

// Benchmark returns the international benchmark price per gram.
func (e Engine) Benchmark() float64 { return e.price.Benchmark }

// TaxRate returns the combined tax rate.
func (e Engine) TaxRate() float64 { return e.tax.CombinedRate() }

// TaxPerGram returns the per-gram tax applied to the benchmark.
func (e Engine) TaxPerGram() float64 {
	return e.price.Benchmark * e.tax.CombinedRate()
}

// ListedPricePerGram returns the per-gram listed price for a tier at a store.
// Formula: ((benchmark + tax_per_gram) * floating_coeff) + tier_markup.
func (e Engine) ListedPricePerGram(store model.StoreConfig, tier model.WeightTier) float64 {
	base := (e.price.Benchmark + e.TaxPerGram()) * store.FloatingCoeff
	return Round2(base + tier.MarkupPerGram)
}

// WorkFeePerGram returns the per-gram work fee for a tier.
func (e Engine) WorkFeePerGram(tier model.WeightTier) float64 {
	return Round2(tier.WorkFeePerGram)
}

// SellingPerGram returns the per-gram selling price (listed + work fee).
func (e Engine) SellingPerGram(store model.StoreConfig, tier model.WeightTier) float64 {
	return Round2(e.ListedPricePerGram(store, tier) + e.WorkFeePerGram(tier))
}

// SellingPrice returns the total selling price for a piece of the given weight.
func (e Engine) SellingPrice(store model.StoreConfig, tier model.WeightTier, grams float64) float64 {
	return Round2(e.SellingPerGram(store, tier) * grams)
}

// Round2 rounds a value to two decimal places (cents). Non-finite values are
// returned unchanged so callers can detect them.
func Round2(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return v
	}
	return math.Round(v*100) / 100
}
