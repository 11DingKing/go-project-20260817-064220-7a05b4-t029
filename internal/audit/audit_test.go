package audit

import (
	"testing"

	"goldpricer/internal/model"
)

func baseSnapshot(benchmark float64) model.Snapshot {
	return model.Snapshot{
		Price: model.PriceConfig{
			Price: model.GoldPriceParams{Benchmark: benchmark, RecycleCoeff: 0.98, MinThreshold: 300, MaxThreshold: 800},
			Tax:   model.TaxPolicy{VATRate: 0.13, ConsumptionRate: 0.05},
			Tiers: []model.WeightTier{{ID: "t1", MinGrams: 0, MaxGrams: 5, MarkupPerGram: 12, WorkFeePerGram: 8, LossRate: 0.02}},
		},
		Stores: []model.StoreConfig{
			{ID: "BJ01", FloatingCoeff: 1.02, SafetyLineGrams: 200, MaxGiftAllowance: 100},
		},
		Inventory: []model.InventoryItem{
			{StoreID: "BJ01", TierID: "t1", Grams: 80},
		},
	}
}

func findAnomaly(code string, list []Anomaly) (Anomaly, bool) {
	for _, a := range list {
		if a.Code == code {
			return a, true
		}
	}
	return Anomaly{}, false
}

func TestChecker_PriceOutOfRange(t *testing.T) {
	c := NewChecker(baseSnapshot(900)) // above max 800
	out := c.CheckPrice()
	if len(out) != 1 || out[0].Code != "PRICE_ABOVE_THRESHOLD" {
		t.Fatalf("expected above-threshold anomaly, got %+v", out)
	}
	if out[0].Severity != SeverityCritical {
		t.Fatalf("expected critical severity, got %v", out[0].Severity)
	}

	c2 := NewChecker(baseSnapshot(100)) // below min 300
	out2 := c2.CheckPrice()
	if len(out2) != 1 || out2[0].Code != "PRICE_BELOW_THRESHOLD" {
		t.Fatalf("expected below-threshold anomaly, got %+v", out2)
	}

	c3 := NewChecker(baseSnapshot(500)) // in range
	if len(c3.CheckPrice()) != 0 {
		t.Fatalf("expected no price anomalies in range, got %+v", c3.CheckPrice())
	}
}

func TestChecker_InventoryBelowSafety(t *testing.T) {
	snap := baseSnapshot(500)
	snap.Stores[0].SafetyLineGrams = 200
	snap.Inventory[0].Grams = 80 // total 80 < 200
	out := NewChecker(snap).CheckInventory(snap)
	if len(out) != 1 || out[0].Code != "INVENTORY_BELOW_SAFETY" || out[0].StoreID != "BJ01" {
		t.Fatalf("expected inventory below safety, got %+v", out)
	}
	// replenishment suggestion amount
	if out[0].Detail["stock_grams"] != 80 || out[0].Detail["safety_line_grams"] != 200 {
		t.Fatalf("unexpected detail: %+v", out[0].Detail)
	}

	// above safety -> no anomaly
	snap.Inventory[0].Grams = 250
	if len(NewChecker(snap).CheckInventory(snap)) != 0 {
		t.Fatal("expected no inventory anomaly above safety line")
	}
}

func TestChecker_Inversion(t *testing.T) {
	// Build a snapshot where recycle >= listed: recycle_coeff 1.0, no markup, coeff 1.0, no tax
	snap := model.Snapshot{
		Price: model.PriceConfig{
			Price: model.GoldPriceParams{Benchmark: 500, RecycleCoeff: 1.0, MinThreshold: 1, MaxThreshold: 10000},
			Tax:   model.TaxPolicy{},
			Tiers: []model.WeightTier{{ID: "t1", MinGrams: 0, MaxGrams: 5, MarkupPerGram: 0, LossRate: 0}},
		},
		Stores:    []model.StoreConfig{{ID: "S1", FloatingCoeff: 1.0, MaxGiftAllowance: 10}},
		Inventory: []model.InventoryItem{{StoreID: "S1", TierID: "t1", Grams: 1}},
	}
	out := NewChecker(snap).CheckInversions(snap)
	if len(out) != 1 || out[0].Code != "PRICE_INVERSION" {
		t.Fatalf("expected price inversion, got %+v", out)
	}
	if out[0].Detail["recycle_per_gram"] != 500 || out[0].Detail["listed_per_gram"] != 500 {
		t.Fatalf("unexpected inversion detail: %+v", out[0].Detail)
	}

	// Normal snapshot -> no inversion
	if got := NewChecker(baseSnapshot(500)).CheckInversions(baseSnapshot(500)); len(got) != 0 {
		t.Fatalf("expected no inversion, got %+v", got)
	}
}

func TestChecker_CheckAll_Orders(t *testing.T) {
	snap := baseSnapshot(900)    // price anomaly
	snap.Inventory[0].Grams = 10 // below safety
	all := NewChecker(snap).CheckAll(snap)
	// should contain both price and inventory anomalies, deterministically sorted by Code
	if len(all) < 2 {
		t.Fatalf("expected at least 2 anomalies, got %d", len(all))
	}
	for i := 1; i < len(all); i++ {
		if all[i-1].Code > all[i].Code {
			t.Fatalf("anomalies not sorted by code at %d: %s > %s", i, all[i-1].Code, all[i].Code)
		}
	}
	if _, ok := findAnomaly("PRICE_ABOVE_THRESHOLD", all); !ok {
		t.Fatal("missing price anomaly in CheckAll")
	}
	if _, ok := findAnomaly("INVENTORY_BELOW_SAFETY", all); !ok {
		t.Fatal("missing inventory anomaly in CheckAll")
	}
}
