// Package output assembles the price-list, replenishment and anomaly payloads
// from computed prices, writes them to disk atomically, and renders a
// human-readable table for the cashier's terminal.
package output

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"

	"goldpricer/internal/audit"
	"goldpricer/internal/model"
	"goldpricer/internal/pricing"
)

// PriceRow is one line of a store's price list (one tier).
type PriceRow struct {
	StoreID          string  `json:"store_id"`
	StoreName        string  `json:"store_name"`
	TierID           string  `json:"tier_id"`
	TierName         string  `json:"tier_name"`
	ListedPerGram    float64 `json:"listed_per_gram"`
	WorkFeePerGram   float64 `json:"work_fee_per_gram"`
	SellingPerGram   float64 `json:"selling_per_gram"`
	RecyclePerGram   float64 `json:"recycle_per_gram"`
	SampleGrams      float64 `json:"sample_grams"`
	SampleSelling    float64 `json:"sample_selling_price"`
	SampleTradeIn    float64 `json:"sample_trade_in_value"`
	GiftAllowance    float64 `json:"gift_allowance"`
	MaxGiftAllowance float64 `json:"max_gift_allowance"`
}

// PriceList is the frozen daily price table.
type PriceList struct {
	Version     string     `json:"version"`
	GeneratedAt string     `json:"generated_at"`
	Benchmark   float64    `json:"benchmark"`
	TaxRate     float64    `json:"tax_rate"`
	Rows        []PriceRow `json:"rows"`
}

// Replenishment is a per-store suggested restock line.
type Replenishment struct {
	StoreID         string  `json:"store_id"`
	StoreName       string  `json:"store_name"`
	CurrentGrams    float64 `json:"current_grams"`
	SafetyLineGrams float64 `json:"safety_line_grams"`
	SuggestedGrams  float64 `json:"suggested_grams"`
}

// AnomalyList wraps anomalies with their version.
type AnomalyList struct {
	Version   string          `json:"version"`
	Anomalies []audit.Anomaly `json:"anomalies"`
}

// Bundle is the complete output set.
type Bundle struct {
	PriceList     PriceList
	Replenishment []Replenishment
}

// MakeRow computes a single price row for a store/tier.
func MakeRow(store model.StoreConfig, tier model.WeightTier, eng pricing.Engine) PriceRow {
	sample := tier.RepresentativeGrams()
	return PriceRow{
		StoreID:          store.ID,
		StoreName:        store.Name,
		TierID:           tier.ID,
		TierName:         tier.Name,
		ListedPerGram:    eng.ListedPricePerGram(store, tier),
		WorkFeePerGram:   eng.WorkFeePerGram(tier),
		SellingPerGram:   eng.SellingPerGram(store, tier),
		RecyclePerGram:   eng.RecyclePricePerGram(store),
		SampleGrams:      pricing.Round2(sample),
		SampleSelling:    eng.SellingPrice(store, tier, sample),
		SampleTradeIn:    eng.TradeInValue(store, sample, tier.LossRate),
		GiftAllowance:    store.GiftAllowance,
		MaxGiftAllowance: store.MaxGiftAllowance,
	}
}

// MakeReplenishment computes a store's suggested restock line.
func MakeReplenishment(snap model.Snapshot, store model.StoreConfig) Replenishment {
	total := snap.TotalGramsForStore(store.ID)
	suggested := store.SafetyLineGrams - total
	if suggested < 0 {
		suggested = 0
	}
	return Replenishment{
		StoreID:         store.ID,
		StoreName:       store.Name,
		CurrentGrams:    pricing.Round2(total),
		SafetyLineGrams: store.SafetyLineGrams,
		SuggestedGrams:  pricing.Round2(suggested),
	}
}

// Assemble sorts rows/replenishment and wraps them into a Bundle.
func Assemble(version, generatedAt string, benchmark, taxRate float64, rows []PriceRow, repl []Replenishment) Bundle {
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].StoreID != rows[j].StoreID {
			return rows[i].StoreID < rows[j].StoreID
		}
		return rows[i].TierID < rows[j].TierID
	})
	sort.SliceStable(repl, func(i, j int) bool { return repl[i].StoreID < repl[j].StoreID })
	return Bundle{
		PriceList: PriceList{
			Version:     version,
			GeneratedAt: generatedAt,
			Benchmark:   benchmark,
			TaxRate:     taxRate,
			Rows:        rows,
		},
		Replenishment: repl,
	}
}

// MarshalPriceList returns indented JSON for a price list.
func MarshalPriceList(pl PriceList) ([]byte, error) { return marshalIndent(pl) }

// MarshalAnomalies returns indented JSON for an anomaly list.
func MarshalAnomalies(an AnomalyList) ([]byte, error) { return marshalIndent(an) }

// MarshalReplenishment returns indented JSON for replenishment lines.
func MarshalReplenishment(r []Replenishment) ([]byte, error) { return marshalIndent(r) }

func marshalIndent(v any) ([]byte, error) {
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return []byte(buf.String()), nil
}

// WriteFiles writes the bundle and anomalies as JSON files in outDir, atomically.
func WriteFiles(outDir string, b Bundle, anomalies []audit.Anomaly) error {
	an := AnomalyList{Version: b.PriceList.Version, Anomalies: anomalies}
	if err := writeFile(filepath.Join(outDir, "price_list.json"), b.PriceList); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(outDir, "anomalies.json"), an); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(outDir, "replenishment.json"), b.Replenishment); err != nil {
		return err
	}
	return nil
}

func writeFile(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writeAtomic(path, data)
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return err
	}
	return nil
}

// FormatTable renders a human-readable price list and anomaly summary.
func FormatTable(pl PriceList, anomalies []audit.Anomaly) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "价目表 版本 %s  基准金价 %.2f 元/克  综合税率 %.2f%%  生成 %s\n",
		pl.Version, pl.Benchmark, pl.TaxRate*100, pl.GeneratedAt)
	tw := tabwriter.NewWriter(&sb, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "门店\t档位\t挂牌价/克\t工费/克\t售价/克\t回收价/克\t赠品额度")
	for _, r := range pl.Rows {
		fmt.Fprintf(tw, "%s\t%s\t%.2f\t%.2f\t%.2f\t%.2f\t%.2f\n",
			r.StoreID, r.TierID, r.ListedPerGram, r.WorkFeePerGram,
			r.SellingPerGram, r.RecyclePerGram, r.GiftAllowance)
	}
	tw.Flush()
	if len(anomalies) > 0 {
		fmt.Fprintf(&sb, "\n异常清单 (%d):\n", len(anomalies))
		for _, a := range anomalies {
			fmt.Fprintf(&sb, "  [%s] %s: %s\n", a.Severity, a.Code, a.Message)
		}
	} else {
		fmt.Fprintln(&sb, "\n异常清单: 无")
	}
	return sb.String()
}
