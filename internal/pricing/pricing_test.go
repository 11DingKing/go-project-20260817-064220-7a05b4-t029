package pricing

import (
	"math"
	"testing"

	"goldpricer/internal/model"
)

func samplePriceConfig() model.PriceConfig {
	return model.PriceConfig{
		Price: model.GoldPriceParams{Benchmark: 500, RecycleCoeff: 0.98, MinThreshold: 300, MaxThreshold: 800},
		Tax:   model.TaxPolicy{VATRate: 0.13, ConsumptionRate: 0.05},
		Tiers: []model.WeightTier{{ID: "t1", MinGrams: 0, MaxGrams: 5, MarkupPerGram: 12, WorkFeePerGram: 8, LossRate: 0.02}},
	}
}

func TestEngine_ListedPricePerGram(t *testing.T) {
	eng := NewEngine(samplePriceConfig())
	store := model.StoreConfig{ID: "s1", FloatingCoeff: 1.02}
	tier := model.WeightTier{ID: "t1", MinGrams: 0, MaxGrams: 5, MarkupPerGram: 12, WorkFeePerGram: 8, LossRate: 0.02}

	// tax_per_gram = 500 * 0.18 = 90
	// base = (500 + 90) * 1.02 = 601.8
	// listed = 601.8 + 12 = 613.8
	want := 613.8
	if got := eng.ListedPricePerGram(store, tier); got != want {
		t.Fatalf("listed per gram = %v, want %v", got, want)
	}
}

func TestEngine_SellingPrice(t *testing.T) {
	eng := NewEngine(samplePriceConfig())
	store := model.StoreConfig{ID: "s1", FloatingCoeff: 1.02}
	tier := model.WeightTier{ID: "t1", MinGrams: 0, MaxGrams: 5, MarkupPerGram: 12, WorkFeePerGram: 8, LossRate: 0.02}

	// selling_per_gram = listed (613.8) + work_fee (8) = 621.8
	if got := eng.SellingPerGram(store, tier); got != 621.8 {
		t.Fatalf("selling per gram = %v, want 621.8", got)
	}
	// selling price for 3g = 621.8 * 3 = 1865.4
	if got := eng.SellingPrice(store, tier, 3); got != 1865.4 {
		t.Fatalf("selling price = %v, want 1865.4", got)
	}
}

func TestEngine_RecycleAndTradeIn(t *testing.T) {
	eng := NewEngine(samplePriceConfig())
	store := model.StoreConfig{ID: "s1", FloatingCoeff: 1.02} // recycle_coeff 0 -> use global 0.98

	// recycle_per_gram = 500 * 0.98 = 490
	if got := eng.RecyclePricePerGram(store); got != 490 {
		t.Fatalf("recycle per gram = %v, want 490", got)
	}
	// trade-in for 10g at 2% loss = 490 * 10 * 0.98 = 4802
	if got := eng.TradeInValue(store, 10, 0.02); got != 4802 {
		t.Fatalf("trade-in value = %v, want 4802", got)
	}

	// store override
	storeOverride := model.StoreConfig{ID: "s2", FloatingCoeff: 1.0, RecycleCoeff: 0.95}
	if got := eng.RecyclePricePerGram(storeOverride); got != 475 {
		t.Fatalf("recycle per gram with override = %v, want 475", got)
	}
}

func TestEngine_NetPayable(t *testing.T) {
	eng := NewEngine(samplePriceConfig())
	if got := eng.NetPayable(1000, 300); got != 700 {
		t.Fatalf("net payable = %v, want 700", got)
	}
}

func TestEngine_Inverted(t *testing.T) {
	eng := NewEngine(samplePriceConfig())
	// Normal: recycle 490 < listed ~613.8 -> not inverted
	store := model.StoreConfig{ID: "s1", FloatingCoeff: 1.02}
	tier := model.WeightTier{ID: "t1", MinGrams: 0, MaxGrams: 5, MarkupPerGram: 12, WorkFeePerGram: 8, LossRate: 0.02}
	if eng.Inverted(store, tier) {
		t.Fatal("should not be inverted in normal case")
	}

	// Inverted: recycle_coeff 1.0 with no markup -> recycle 500 >= listed (500+tax)*coeff+0
	// Make a config where recycle >= listed: high recycle coeff + zero markup + coeff 1
	pc := model.PriceConfig{
		Price: model.GoldPriceParams{Benchmark: 500, RecycleCoeff: 1.0, MinThreshold: 1, MaxThreshold: 10000},
		Tax:   model.TaxPolicy{},
		Tiers: []model.WeightTier{{ID: "t1", MinGrams: 0, MaxGrams: 5, MarkupPerGram: 0, LossRate: 0}},
	}
	eng2 := NewEngine(pc)
	plainStore := model.StoreConfig{ID: "s1", FloatingCoeff: 1.0}
	// listed = (500 + 0) * 1.0 + 0 = 500 ; recycle = 500 * 1.0 = 500 -> inverted (>=)
	if !eng2.Inverted(plainStore, pc.Tiers[0]) {
		t.Fatal("should be inverted when recycle >= listed")
	}
}

func TestRound2(t *testing.T) {
	cases := map[float64]float64{
		3.14159: 3.14,
		2.71828: 2.72,
		1.999:   2.0,
		0.0:     0.0,
	}
	for in, want := range cases {
		if got := Round2(in); got != want {
			t.Errorf("Round2(%v) = %v, want %v", in, got, want)
		}
	}
	// non-finite passthrough
	if got := Round2(math.NaN()); !math.IsNaN(got) {
		t.Errorf("Round2(NaN) should pass through, got %v", got)
	}
	if got := Round2(math.Inf(1)); !math.IsInf(got, 1) {
		t.Errorf("Round2(+Inf) should pass through, got %v", got)
	}
}
