// Command goldpricer is a gold-jewellery chain store daily pricing and trade-in
// valuation tool. It reads local JSON files for the daily gold price parameters,
// store coefficients and inventory, computes per-gram listed prices, work fees,
// old-gold recycling values and suggested replenishment, detects anomalies,
// freezes the day's price list under a versioned state store, and supports
// role-separated read (cashier) and gift-allowance adjustment (consultant).
//
// Exit codes: 0 success, 2 invalid parameters, 3 data out of bounds,
// 4 calculation failure.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"goldpricer/internal/compute"
	"goldpricer/internal/input"
	"goldpricer/internal/model"
	"goldpricer/internal/output"
	"goldpricer/internal/permissions"
	"goldpricer/internal/state"
)

const (
	exitSuccess           = 0
	exitInvalidParam      = 2
	exitDataOutOfBounds   = 3
	exitCalculationFailed = 4
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(exitInvalidParam)
	}
	var code int
	switch os.Args[1] {
	case "compute":
		code = runCompute(os.Args[2:])
	case "show":
		code = runShow(os.Args[2:])
	case "adjust":
		code = runAdjust(os.Args[2:])
	case "rollback":
		code = runRollback(os.Args[2:])
	case "version":
		code = runVersion(os.Args[2:])
	case "-h", "--help", "help":
		usage()
		code = exitSuccess
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", os.Args[1])
		usage()
		code = exitInvalidParam
	}
	os.Exit(code)
}

func usage() {
	fmt.Fprint(os.Stderr, `goldpricer - 金店连锁每日金价与以旧换新计价工具

用法:
  goldpricer compute --prices <p.json> --stores <s.json> --inventory <i.json> \
                     --state-dir <dir> [--out <dir>]
  goldpricer show    --state-dir <dir> [--version <ver>] [--store <id>] \
                     [--role cashier|consultant] [--format table|json]
  goldpricer adjust  --state-dir <dir> --store <id> --amount <n> --role consultant
  goldpricer rollback --state-dir <dir> [--role consultant]
  goldpricer version --state-dir <dir>

退出码: 0=成功 2=参数非法 3=数据越界 4=计算失败
`)
}

// exitCode maps a typed error to an exit code.
func exitCode(err error) int {
	if err == nil {
		return exitSuccess
	}
	var e *model.Error
	if errors.As(err, &e) {
		switch e.Kind {
		case model.KindInvalidParam:
			return exitInvalidParam
		case model.KindDataOutOfBounds:
			return exitDataOutOfBounds
		case model.KindCalculationFailed:
			return exitCalculationFailed
		}
	}
	return exitCalculationFailed
}

func runCompute(args []string) int {
	fs := flag.NewFlagSet("compute", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	prices := fs.String("prices", "", "金价参数文件路径")
	stores := fs.String("stores", "", "门店配置文件路径")
	inventory := fs.String("inventory", "", "库存文件路径")
	stateDir := fs.String("state-dir", ".goldpricer", "状态目录")
	outDir := fs.String("out", "", "价目表输出目录 (默认不输出)")
	if err := fs.Parse(args); err != nil {
		return exitInvalidParam
	}
	if *prices == "" || *stores == "" || *inventory == "" {
		fmt.Fprintln(os.Stderr, "compute 需要 --prices --stores --inventory")
		return exitInvalidParam
	}

	snap, err := input.LoadSnapshot(*prices, *stores, *inventory)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitCode(err)
	}

	res, err := compute.Run(context.Background(), snap, compute.Options{
		StateDir: *stateDir,
		OutDir:   *outDir,
		Now:      time.Now,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitCode(err)
	}

	summary := map[string]any{
		"version":       res.Version,
		"idempotent":    res.Idempotent,
		"rows":          len(res.PriceList.Rows),
		"anomalies":     len(res.Anomalies),
		"replenishment": len(res.Replenishment),
	}
	b, _ := json.MarshalIndent(summary, "", "  ")
	fmt.Println(string(b))
	return exitSuccess
}

func runShow(args []string) int {
	fs := flag.NewFlagSet("show", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	stateDir := fs.String("state-dir", ".goldpricer", "状态目录")
	version := fs.String("version", "", "版本号 (默认当前)")
	storeID := fs.String("store", "", "仅显示该门店")
	role := fs.String("role", "cashier", "角色 cashier|consultant")
	format := fs.String("format", "table", "输出格式 table|json")
	if err := fs.Parse(args); err != nil {
		return exitInvalidParam
	}
	if err := permissions.NewPolicy().Authorise(model.Role(*role), model.OpReadPrice); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitCode(err)
	}

	mgr := state.NewManager(*stateDir)
	ver := *version
	if ver == "" {
		ver = mgr.ActiveVersion()
	}
	if ver == "" {
		fmt.Fprintln(os.Stderr, "没有已冻结的价目表版本")
		return exitDataOutOfBounds
	}

	pl, anomalies, repl, err := mgr.ReadVersionFiles(ver)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitCode(err)
	}
	var priceList output.PriceList
	if err := json.Unmarshal(pl, &priceList); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitCalculationFailed
	}
	var anList output.AnomalyList
	_ = json.Unmarshal(anomalies, &anList)
	var replList []output.Replenishment
	_ = json.Unmarshal(repl, &replList)

	if *storeID != "" {
		priceList.Rows = filterRows(priceList.Rows, *storeID)
	}

	switch *format {
	case "json":
		out := map[string]any{
			"price_list":    priceList,
			"anomalies":     anList.Anomalies,
			"replenishment": replList,
		}
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(b))
	case "table":
		fmt.Print(output.FormatTable(priceList, anList.Anomalies))
	default:
		fmt.Fprintf(os.Stderr, "未知格式: %s (table|json)\n", *format)
		return exitInvalidParam
	}
	return exitSuccess
}

func filterRows(rows []output.PriceRow, storeID string) []output.PriceRow {
	out := make([]output.PriceRow, 0, len(rows))
	for _, r := range rows {
		if r.StoreID == storeID {
			out = append(out, r)
		}
	}
	return out
}

func runAdjust(args []string) int {
	fs := flag.NewFlagSet("adjust", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	stateDir := fs.String("state-dir", ".goldpricer", "状态目录")
	storeID := fs.String("store", "", "门店ID")
	amount := fs.Float64("amount", 0, "赠品额度")
	role := fs.String("role", "consultant", "角色")
	if err := fs.Parse(args); err != nil {
		return exitInvalidParam
	}
	if *storeID == "" {
		fmt.Fprintln(os.Stderr, "adjust 需要 --store")
		return exitInvalidParam
	}
	pol := permissions.NewPolicy()
	if err := pol.Authorise(model.Role(*role), model.OpAdjustGift); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitCode(err)
	}

	mgr := state.NewManager(*stateDir)
	ver := mgr.ActiveVersion()
	if ver == "" {
		fmt.Fprintln(os.Stderr, "没有已冻结版本可调整")
		return exitDataOutOfBounds
	}
	plBytes, _, _, err := mgr.ReadVersionFiles(ver)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitCode(err)
	}
	var pl output.PriceList
	if err := json.Unmarshal(plBytes, &pl); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitCalculationFailed
	}

	store := model.StoreConfig{}
	found := false
	for _, row := range pl.Rows {
		if row.StoreID == *storeID {
			store = model.StoreConfig{ID: row.StoreID, MaxGiftAllowance: row.MaxGiftAllowance}
			found = true
			break
		}
	}
	if !found {
		fmt.Fprintf(os.Stderr, "门店 %s 不在当前价目表中\n", *storeID)
		return exitDataOutOfBounds
	}

	newAmount, err := pol.AdjustGift(store, model.Role(*role), *amount)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitCode(err)
	}

	changed := false
	for i := range pl.Rows {
		if pl.Rows[i].StoreID == *storeID && pl.Rows[i].GiftAllowance != newAmount {
			pl.Rows[i].GiftAllowance = newAmount
			changed = true
		}
	}

	newPL, err := output.MarshalPriceList(pl)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitCalculationFailed
	}
	if err := mgr.UpdatePriceList(ver, newPL); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitCode(err)
	}

	if changed {
		fmt.Printf("门店 %s 赠品额度已调整为 %.2f (版本 %s)\n", *storeID, newAmount, ver)
	} else {
		fmt.Printf("门店 %s 赠品额度保持 %.2f (版本 %s, 幂等无变化)\n", *storeID, newAmount, ver)
	}
	return exitSuccess
}

func runRollback(args []string) int {
	fs := flag.NewFlagSet("rollback", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	stateDir := fs.String("state-dir", ".goldpricer", "状态目录")
	role := fs.String("role", "consultant", "角色")
	if err := fs.Parse(args); err != nil {
		return exitInvalidParam
	}
	if err := permissions.NewPolicy().Authorise(model.Role(*role), model.OpRollback); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitCode(err)
	}
	mgr := state.NewManager(*stateDir)
	v, err := mgr.Rollback()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitCode(err)
	}
	fmt.Printf("已回滚至版本 %s\n", v)
	return exitSuccess
}

func runVersion(args []string) int {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	stateDir := fs.String("state-dir", ".goldpricer", "状态目录")
	if err := fs.Parse(args); err != nil {
		return exitInvalidParam
	}
	mgr := state.NewManager(*stateDir)
	mf, err := mgr.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitCode(err)
	}
	fmt.Printf("当前版本: %s\n", mf.CurrentVersion)
	fmt.Printf("上一次良好版本: %s\n", mf.LastGoodVersion)
	fmt.Printf("更新时间: %s\n", mf.UpdatedAt)
	fmt.Printf("版本总数: %d\n", len(mf.Versions))
	return exitSuccess
}
