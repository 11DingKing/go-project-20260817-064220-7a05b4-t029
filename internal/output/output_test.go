package output

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goldpricer/internal/audit"
	"goldpricer/internal/model"
	"goldpricer/internal/pricing"
)

func testEngine() pricing.Engine {
	return pricing.NewEngine(model.PriceConfig{
		Price: model.GoldPriceParams{Benchmark: 500, RecycleCoeff: 0.98, MinThreshold: 300, MaxThreshold: 800},
		Tax:   model.TaxPolicy{VATRate: 0.13, ConsumptionRate: 0.05},
		Tiers: []model.WeightTier{{ID: "t1", Name: "small", MinGrams: 0, MaxGrams: 5, MarkupPerGram: 12, WorkFeePerGram: 8, LossRate: 0.02}},
	})
}

func TestMakeRow(t *testing.T) {
	eng := testEngine()
	store := model.StoreConfig{ID: "s1", Name: "BJ", FloatingCoeff: 1.02, GiftAllowance: 50, MaxGiftAllowance: 200}
	tier := model.WeightTier{ID: "t1", Name: "small", MinGrams: 0, MaxGrams: 5, MarkupPerGram: 12, WorkFeePerGram: 8, LossRate: 0.02}
	row := MakeRow(store, tier, eng)
	// listed = (500+90)*1.02 + 12 = 613.8 ; selling_per_gram = 621.8
	if row.ListedPerGram != 613.8 || row.SellingPerGram != 621.8 {
		t.Fatalf("row = %+v", row)
	}
	if row.SampleGrams != 2.5 { // (0+5)/2
		t.Fatalf("sample grams = %v, want 2.5", row.SampleGrams)
	}
	// recycle 490 ; trade-in for 2.5g at 2% loss = 490*2.5*0.98 = 1200.5
	if row.SampleTradeIn != 1200.5 {
		t.Fatalf("sample trade-in = %v, want 1200.5", row.SampleTradeIn)
	}
	if row.GiftAllowance != 50 || row.MaxGiftAllowance != 200 {
		t.Fatalf("gift fields = %+v", row)
	}
}

func TestAssemble_SortsAndWraps(t *testing.T) {
	eng := testEngine()
	// rows intentionally out of order
	rows := []PriceRow{
		{StoreID: "B", TierID: "t1"},
		{StoreID: "A", TierID: "t2"},
		{StoreID: "A", TierID: "t1"},
	}
	repl := []Replenishment{{StoreID: "B"}, {StoreID: "A"}}
	b := Assemble("v1", "2026", eng.Benchmark(), 0.18, rows, repl)
	if b.PriceList.Rows[0].StoreID != "A" || b.PriceList.Rows[0].TierID != "t1" {
		t.Fatalf("rows not sorted: %+v", b.PriceList.Rows)
	}
	if b.PriceList.Rows[2].StoreID != "B" {
		t.Fatalf("rows not sorted: %+v", b.PriceList.Rows)
	}
	if b.Replenishment[0].StoreID != "A" {
		t.Fatalf("replenishment not sorted: %+v", b.Replenishment)
	}
	if b.PriceList.Version != "v1" || b.PriceList.Benchmark != 500 || b.PriceList.TaxRate != 0.18 {
		t.Fatalf("header fields wrong: %+v", b.PriceList)
	}
}

func TestWriteFiles(t *testing.T) {
	dir := t.TempDir()
	eng := testEngine()
	store := model.StoreConfig{ID: "s1", Name: "BJ", FloatingCoeff: 1.02, MaxGiftAllowance: 100}
	tier := model.WeightTier{ID: "t1", Name: "small", MinGrams: 0, MaxGrams: 5, MarkupPerGram: 12, WorkFeePerGram: 8, LossRate: 0.02}
	rows := []PriceRow{MakeRow(store, tier, eng)}
	bundle := Assemble("v1", "2026", eng.Benchmark(), 0.18, rows, []Replenishment{{StoreID: "s1"}})
	anoms := []audit.Anomaly{{Code: "X", Severity: audit.SeverityWarning, Message: "m"}}
	if err := WriteFiles(dir, bundle, anoms); err != nil {
		t.Fatalf("write files: %v", err)
	}
	for _, name := range []string{"price_list.json", "anomalies.json", "replenishment.json"} {
		if _, err := os.ReadFile(filepath.Join(dir, name)); err != nil {
			t.Errorf("missing %s: %v", name, err)
		}
	}
	// marshal helpers should round-trip
	plBytes, err := MarshalPriceList(bundle.PriceList)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(plBytes), `"version": "v1"`) {
		t.Fatalf("marshalled price list missing version: %s", plBytes)
	}
}

func TestFormatTable(t *testing.T) {
	eng := testEngine()
	store := model.StoreConfig{ID: "s1", Name: "BJ", FloatingCoeff: 1.02, MaxGiftAllowance: 100}
	tier := model.WeightTier{ID: "t1", Name: "small", MinGrams: 0, MaxGrams: 5, MarkupPerGram: 12, WorkFeePerGram: 8, LossRate: 0.02}
	rows := []PriceRow{MakeRow(store, tier, eng)}
	bundle := Assemble("v1", "2026", eng.Benchmark(), 0.18, rows, nil)
	out := FormatTable(bundle.PriceList, nil)
	if !strings.Contains(out, "价目表") || !strings.Contains(out, "异常清单: 无") {
		t.Fatalf("table output missing expected sections:\n%s", out)
	}
	out2 := FormatTable(bundle.PriceList, []audit.Anomaly{{Code: "C", Severity: audit.SeverityCritical, Message: "boom"}})
	if !strings.Contains(out2, "boom") || !strings.Contains(out2, "异常清单 (1)") {
		t.Fatalf("table output missing anomaly:\n%s", out2)
	}
}
