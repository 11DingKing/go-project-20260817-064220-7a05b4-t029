// Package input loads and cross-validates the tool's local JSON input files
// and computes a deterministic hash used for idempotency.
package input

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"

	"goldpricer/internal/model"
)

// LoadPriceConfig reads the daily price/tax/tier policy file.
func LoadPriceConfig(path string) (model.PriceConfig, error) {
	var pc model.PriceConfig
	if err := readJSON(path, &pc); err != nil {
		return model.PriceConfig{}, model.WrapError(model.KindInvalidParam, "input.load_price", err)
	}
	return pc, nil
}

// LoadStores reads the store configuration file.
func LoadStores(path string) ([]model.StoreConfig, error) {
	var stores []model.StoreConfig
	if err := readJSON(path, &stores); err != nil {
		return nil, model.WrapError(model.KindInvalidParam, "input.load_stores", err)
	}
	return stores, nil
}

// LoadInventory reads the per-store/per-tier inventory file.
func LoadInventory(path string) ([]model.InventoryItem, error) {
	var inv []model.InventoryItem
	if err := readJSON(path, &inv); err != nil {
		return nil, model.WrapError(model.KindInvalidParam, "input.load_inventory", err)
	}
	return inv, nil
}

// LoadSnapshot loads all three files and cross-validates them into a Snapshot.
func LoadSnapshot(pricePath, storesPath, inventoryPath string) (model.Snapshot, error) {
	pc, err := LoadPriceConfig(pricePath)
	if err != nil {
		return model.Snapshot{}, err
	}
	stores, err := LoadStores(storesPath)
	if err != nil {
		return model.Snapshot{}, err
	}
	inv, err := LoadInventory(inventoryPath)
	if err != nil {
		return model.Snapshot{}, err
	}
	snap := model.Snapshot{Price: pc, Stores: stores, Inventory: inv}
	if err := snap.Validate(); err != nil {
		return model.Snapshot{}, err
	}
	return snap, nil
}

// readJSON opens, decodes (rejecting unknown fields) and closes a JSON file.
func readJSON(path string, v any) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}
	return nil
}

// SnapshotHash returns a deterministic hex SHA-256 of a snapshot.
// The snapshot is canonicalised (sorted tiers/stores/inventory) so that
// logically-identical inputs always produce the same hash.
func SnapshotHash(s model.Snapshot) (string, error) {
	canonical, err := canonicalBytes(s)
	if err != nil {
		return "", model.WrapError(model.KindCalculationFailed, "input.hash", err)
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}

// canonicalBytes produces stable JSON for hashing.
func canonicalBytes(s model.Snapshot) ([]byte, error) {
	tiers := append([]model.WeightTier(nil), s.Price.Tiers...)
	sort.Slice(tiers, func(i, j int) bool { return tiers[i].ID < tiers[j].ID })

	stores := append([]model.StoreConfig(nil), s.Stores...)
	sort.Slice(stores, func(i, j int) bool { return stores[i].ID < stores[j].ID })

	inv := append([]model.InventoryItem(nil), s.Inventory...)
	sort.Slice(inv, func(i, j int) bool {
		if inv[i].StoreID != inv[j].StoreID {
			return inv[i].StoreID < inv[j].StoreID
		}
		return inv[i].TierID < inv[j].TierID
	})

	canonical := struct {
		Price     model.GoldPriceParams `json:"price"`
		Tax       model.TaxPolicy       `json:"tax"`
		Tiers     []model.WeightTier    `json:"tiers"`
		Stores    []model.StoreConfig   `json:"stores"`
		Inventory []model.InventoryItem `json:"inventory"`
	}{
		Price:     s.Price.Price,
		Tax:       s.Price.Tax,
		Tiers:     tiers,
		Stores:    stores,
		Inventory: inv,
	}

	var buf bytes.Buffer
	if err := encodeCanonical(&buf, canonical); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// encodeCanonical writes JSON with sorted map keys and no trailing whitespace surprises.
func encodeCanonical(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	return enc.Encode(v)
}
