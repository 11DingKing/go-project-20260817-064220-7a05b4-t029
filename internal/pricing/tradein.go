package pricing

import "goldpricer/internal/model"

// RecyclePricePerGram returns the per-gram old-gold recycling price for a store.
// It applies the store-specific recycle coefficient, falling back to the global one.
func (e Engine) RecyclePricePerGram(store model.StoreConfig) float64 {
	coeff := store.EffectiveRecycleCoeff(e.price.RecycleCoeff)
	return Round2(e.price.Benchmark * coeff)
}

// TradeInValue returns the trade-in value for old gold of the given weight and
// loss rate: recycle_per_gram * grams * (1 - loss_rate).
func (e Engine) TradeInValue(store model.StoreConfig, grams, lossRate float64) float64 {
	perGram := e.RecyclePricePerGram(store)
	return Round2(perGram * grams * (1 - lossRate))
}

// NetPayable returns the amount the customer pays after applying a trade-in
// deduction. It does not guard against inversions; audit is responsible for
// flagging those.
func (e Engine) NetPayable(sellingPrice, tradeInValue float64) float64 {
	return Round2(sellingPrice - tradeInValue)
}

// Inverted reports whether the recycling price meets or exceeds the listed price
// for a store/tier (a price inversion that would allow arbitrage).
func (e Engine) Inverted(store model.StoreConfig, tier model.WeightTier) bool {
	return e.RecyclePricePerGram(store) >= e.ListedPricePerGram(store, tier)
}
