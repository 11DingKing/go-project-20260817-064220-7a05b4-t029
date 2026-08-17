package input

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goldpricer/internal/model"
)

func writeTemp(t *testing.T, name, content string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return p
}

const pricesJSON = `{
  "price": {"benchmark": 500, "recycle_coeff": 0.98, "min_threshold": 300, "max_threshold": 800},
  "tax": {"name": "2026新政", "vat_rate": 0.13, "consumption_rate": 0.05},
  "tiers": [
    {"id": "t1", "name": "5g以下", "min_grams": 0, "max_grams": 5, "markup_per_gram": 12, "work_fee_per_gram": 8, "loss_rate": 0.02},
    {"id": "t2", "name": "5-20g", "min_grams": 5, "max_grams": 20, "markup_per_gram": 8, "work_fee_per_gram": 6, "loss_rate": 0.015}
  ]
}`

const storesJSON = `[
  {"id": "BJ01", "name": "北京旗舰店", "floating_coeff": 1.02, "recycle_coeff": 0, "safety_line_grams": 200, "gift_allowance": 50, "max_gift_allowance": 200},
  {"id": "SH01", "name": "上海店", "floating_coeff": 1.05, "recycle_coeff": 0.97, "safety_line_grams": 150, "gift_allowance": 30, "max_gift_allowance": 150}
]`

const inventoryJSON = `[
  {"store_id": "BJ01", "tier_id": "t1", "grams": 80},
  {"store_id": "BJ01", "tier_id": "t2", "grams": 100},
  {"store_id": "SH01", "tier_id": "t1", "grams": 40}
]`

func TestLoadSnapshot_Valid(t *testing.T) {
	snap, err := LoadSnapshot(
		writeTemp(t, "prices.json", pricesJSON),
		writeTemp(t, "stores.json", storesJSON),
		writeTemp(t, "inventory.json", inventoryJSON),
	)
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if len(snap.Stores) != 2 || len(snap.Price.Tiers) != 2 || len(snap.Inventory) != 3 {
		t.Fatalf("unexpected snapshot sizes: %+v", snap)
	}
	if _, ok := snap.Price.TierByID("t1"); !ok {
		t.Fatal("tier t1 missing")
	}
}

func TestLoadSnapshot_MissingFile(t *testing.T) {
	_, err := LoadSnapshot(
		writeTemp(t, "prices.json", pricesJSON),
		filepath.Join(t.TempDir(), "does-not-exist.json"),
		writeTemp(t, "inventory.json", inventoryJSON),
	)
	if err == nil {
		t.Fatal("expected error for missing file")
	}
	var e *model.Error
	if !errorKind(err, model.KindInvalidParam) {
		t.Fatalf("expected invalid_param, got %v (%v)", err, errors.As(err, &e))
	}
}

func TestLoadSnapshot_UnknownStore(t *testing.T) {
	badInv := `[{"store_id": "ZZ99", "tier_id": "t1", "grams": 10}]`
	_, err := LoadSnapshot(
		writeTemp(t, "prices.json", pricesJSON),
		writeTemp(t, "stores.json", storesJSON),
		writeTemp(t, "inventory.json", badInv),
	)
	if err == nil {
		t.Fatal("expected error for unknown store")
	}
	if !errorKind(err, model.KindDataOutOfBounds) {
		t.Fatalf("expected data_out_of_bounds, got %v", err)
	}
}

func TestLoadSnapshot_RejectsUnknownField(t *testing.T) {
	// add an unknown field; DisallowUnknownFields should reject it
	weird := strings.Replace(pricesJSON, `"benchmark": 500`, `"benchmark": 500, "bogus": 1`, 1)
	_, err := LoadSnapshot(
		writeTemp(t, "prices.json", weird),
		writeTemp(t, "stores.json", storesJSON),
		writeTemp(t, "inventory.json", inventoryJSON),
	)
	if err == nil {
		t.Fatal("expected error for unknown field")
	}
	if !errorKind(err, model.KindInvalidParam) {
		t.Fatalf("expected invalid_param, got %v", err)
	}
}

func TestSnapshotHash_Deterministic(t *testing.T) {
	snap, _ := LoadSnapshot(
		writeTemp(t, "prices.json", pricesJSON),
		writeTemp(t, "stores.json", storesJSON),
		writeTemp(t, "inventory.json", inventoryJSON),
	)
	h1, err := SnapshotHash(snap)
	if err != nil {
		t.Fatalf("hash error: %v", err)
	}
	h2, err := SnapshotHash(snap)
	if err != nil {
		t.Fatalf("hash error: %v", err)
	}
	if h1 != h2 {
		t.Fatalf("hash not deterministic: %s vs %s", h1, h2)
	}

	// reorder inventory lines: logically identical -> same hash
	reordered := `[
      {"store_id": "BJ01", "tier_id": "t2", "grams": 100},
      {"store_id": "BJ01", "tier_id": "t1", "grams": 80},
      {"store_id": "SH01", "tier_id": "t1", "grams": 40}
    ]`
	snap2, _ := LoadSnapshot(
		writeTemp(t, "prices.json", pricesJSON),
		writeTemp(t, "stores.json", storesJSON),
		writeTemp(t, "inventory.json", reordered),
	)
	h3, _ := SnapshotHash(snap2)
	if h1 != h3 {
		t.Fatalf("hash should be order-independent: %s vs %s", h1, h3)
	}

	// different benchmark -> different hash
	changed := strings.Replace(pricesJSON, `"benchmark": 500`, `"benchmark": 510`, 1)
	snap3, _ := LoadSnapshot(
		writeTemp(t, "prices.json", changed),
		writeTemp(t, "stores.json", storesJSON),
		writeTemp(t, "inventory.json", inventoryJSON),
	)
	h4, _ := SnapshotHash(snap3)
	if h1 == h4 {
		t.Fatal("hash should differ when benchmark changes")
	}
}

func errorKind(err error, kind model.ErrorKind) bool {
	var e *model.Error
	return errors.As(err, &e) && e.Kind == kind
}
