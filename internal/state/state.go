// Package state manages the versioned price-list store: it commits new versions
// atomically, supports idempotent look-ups by input hash, and rolls back to the
// last good version on failure. The manifest is updated last via a temp+rename
// so a crash mid-commit never leaves a half-written current version.
package state

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"goldpricer/internal/model"
)

// Manifest tracks committed versions and idempotency state.
type Manifest struct {
	CurrentVersion  string        `json:"current_version"`
	LastGoodVersion string        `json:"last_good_version"`
	UpdatedAt       string        `json:"updated_at"`
	Versions        []VersionMeta `json:"versions"`
}

// VersionMeta describes one committed price-list version.
type VersionMeta struct {
	Version       string `json:"version"`
	InputHash     string `json:"input_hash"`
	CreatedAt     string `json:"created_at"`
	Status        string `json:"status"`
	PriceListPath string `json:"price_list_path"`
	AnomalyPath   string `json:"anomaly_path"`
	ReplenishPath string `json:"replenish_path"`
}

// Status values for a version.
const (
	StatusActive     = "active"
	StatusSuperseded = "superseded"
	StatusRolledBack = "rolled_back"
)

// Manager owns the on-disk state directory.
type Manager struct {
	stateDir string
	now      func() time.Time
}

// NewManager creates a manager rooted at stateDir.
func NewManager(stateDir string) *Manager {
	return &Manager{stateDir: stateDir, now: time.Now}
}

// WithClock overrides the clock used for version ids and timestamps.
func (m *Manager) WithClock(now func() time.Time) *Manager {
	m.now = now
	return m
}

func (m *Manager) manifestPath() string { return filepath.Join(m.stateDir, "manifest.json") }

// Load reads the manifest, returning an empty one when absent.
func (m *Manager) Load() (*Manifest, error) {
	data, err := os.ReadFile(m.manifestPath())
	if err != nil {
		if os.IsNotExist(err) {
			return &Manifest{}, nil
		}
		return nil, model.WrapError(model.KindCalculationFailed, "state.load", err)
	}
	var mf Manifest
	if err := json.Unmarshal(data, &mf); err != nil {
		return nil, model.WrapError(model.KindCalculationFailed, "state.load", err)
	}
	return &mf, nil
}

// ActiveVersion returns the current active version id (empty if none).
func (m *Manager) ActiveVersion() string {
	mf, err := m.Load()
	if err != nil || mf == nil {
		return ""
	}
	return mf.CurrentVersion
}

// IdempotentVersion returns the active version whose input hash matches, if any.
func (m *Manager) IdempotentVersion(hash string) (string, bool) {
	mf, err := m.Load()
	if err != nil || mf == nil || mf.CurrentVersion == "" {
		return "", false
	}
	for i := range mf.Versions {
		v := &mf.Versions[i]
		if v.Version == mf.CurrentVersion && v.InputHash == hash && v.Status == StatusActive {
			return v.Version, true
		}
	}
	return "", false
}

// NextVersion returns a version id for today, sequenced after existing same-day versions.
func (m *Manager) NextVersion() (string, error) {
	mf, err := m.Load()
	if err != nil {
		return "", err
	}
	prefix := m.now().UTC().Format("20060102") + "-"
	seq := 1
	for i := range mf.Versions {
		v := &mf.Versions[i]
		if len(v.Version) >= len(prefix) && v.Version[:len(prefix)] == prefix {
			var n int
			if _, e := fmt.Sscanf(v.Version[len(prefix):], "%03d", &n); e == nil && n >= seq {
				seq = n + 1
			}
		}
	}
	return fmt.Sprintf("%s%03d", prefix, seq), nil
}

// Commit writes the version's three files atomically and updates the manifest last.
// If the manifest update fails the version directory is removed so the previous
// current version remains active (an implicit rollback).
func (m *Manager) Commit(version, hash string, priceList, anomalies, replenish []byte) error {
	vdir := filepath.Join(m.stateDir, version)
	if err := os.MkdirAll(vdir, 0o755); err != nil {
		return model.WrapError(model.KindCalculationFailed, "state.commit", err)
	}
	plPath := filepath.Join(vdir, "price_list.json")
	anPath := filepath.Join(vdir, "anomalies.json")
	rpPath := filepath.Join(vdir, "replenishment.json")
	if err := WriteAtomic(plPath, priceList); err != nil {
		_ = os.RemoveAll(vdir)
		return model.WrapError(model.KindCalculationFailed, "state.commit", err)
	}
	if err := WriteAtomic(anPath, anomalies); err != nil {
		_ = os.RemoveAll(vdir)
		return model.WrapError(model.KindCalculationFailed, "state.commit", err)
	}
	if err := WriteAtomic(rpPath, replenish); err != nil {
		_ = os.RemoveAll(vdir)
		return model.WrapError(model.KindCalculationFailed, "state.commit", err)
	}
	return m.promote(version, hash, plPath, anPath, rpPath, vdir)
}

// promote updates the manifest to make version current. On failure it removes the
// version directory so the previous current version stays active.
func (m *Manager) promote(version, hash, plPath, anPath, rpPath, vdir string) error {
	mf, err := m.Load()
	if err != nil {
		_ = os.RemoveAll(vdir)
		return err
	}
	previous := mf.CurrentVersion
	for i := range mf.Versions {
		if mf.Versions[i].Version == previous && mf.Versions[i].Status == StatusActive {
			mf.Versions[i].Status = StatusSuperseded
		}
	}
	mf.Versions = append(mf.Versions, VersionMeta{
		Version:       version,
		InputHash:     hash,
		CreatedAt:     m.now().UTC().Format(time.RFC3339),
		Status:        StatusActive,
		PriceListPath: plPath,
		AnomalyPath:   anPath,
		ReplenishPath: rpPath,
	})
	mf.CurrentVersion = version
	if previous != "" {
		mf.LastGoodVersion = previous
	}
	mf.UpdatedAt = m.now().UTC().Format(time.RFC3339)
	if err := m.saveManifest(mf); err != nil {
		_ = os.RemoveAll(vdir)
		return err
	}
	return nil
}

func (m *Manager) saveManifest(mf *Manifest) error {
	if err := os.MkdirAll(m.stateDir, 0o755); err != nil {
		return model.WrapError(model.KindCalculationFailed, "state.save_manifest", err)
	}
	data, err := json.MarshalIndent(mf, "", "  ")
	if err != nil {
		return model.WrapError(model.KindCalculationFailed, "state.save_manifest", err)
	}
	return WriteAtomic(m.manifestPath(), data)
}

// Rollback reverts the current version to the last good version.
func (m *Manager) Rollback() (string, error) {
	mf, err := m.Load()
	if err != nil {
		return "", err
	}
	if mf.LastGoodVersion == "" {
		return "", model.NewError(model.KindCalculationFailed, "state.rollback",
			"no previous good version to roll back to")
	}
	previous := mf.CurrentVersion
	for i := range mf.Versions {
		switch mf.Versions[i].Version {
		case previous:
			mf.Versions[i].Status = StatusRolledBack
		case mf.LastGoodVersion:
			mf.Versions[i].Status = StatusActive
		}
	}
	mf.CurrentVersion = mf.LastGoodVersion
	mf.LastGoodVersion = ""
	mf.UpdatedAt = m.now().UTC().Format(time.RFC3339)
	if err := m.saveManifest(mf); err != nil {
		return "", err
	}
	return mf.CurrentVersion, nil
}

// ReadVersionFiles returns the stored price list, anomaly and replenishment bytes.
func (m *Manager) ReadVersionFiles(version string) (priceList, anomalies, replenish []byte, err error) {
	mf, lerr := m.Load()
	if lerr != nil {
		return nil, nil, nil, lerr
	}
	var meta VersionMeta
	found := false
	for i := range mf.Versions {
		if mf.Versions[i].Version == version {
			meta = mf.Versions[i]
			found = true
			break
		}
	}
	if !found {
		return nil, nil, nil, model.NewError(model.KindDataOutOfBounds, "state.read", "unknown version: "+version)
	}
	pl, e := os.ReadFile(meta.PriceListPath)
	if e != nil {
		return nil, nil, nil, model.WrapError(model.KindCalculationFailed, "state.read", e)
	}
	an, e := os.ReadFile(meta.AnomalyPath)
	if e != nil {
		return nil, nil, nil, model.WrapError(model.KindCalculationFailed, "state.read", e)
	}
	rp, e := os.ReadFile(meta.ReplenishPath)
	if e != nil {
		return nil, nil, nil, model.WrapError(model.KindCalculationFailed, "state.read", e)
	}
	return pl, an, rp, nil
}

// UpdatePriceList rewrites the price_list.json of a version atomically. Used by
// the gift-allowance adjustment command which must not touch base prices.
func (m *Manager) UpdatePriceList(version string, data []byte) error {
	mf, err := m.Load()
	if err != nil {
		return err
	}
	for i := range mf.Versions {
		if mf.Versions[i].Version == version {
			return WriteAtomic(mf.Versions[i].PriceListPath, data)
		}
	}
	return model.NewError(model.KindDataOutOfBounds, "state.update", "unknown version: "+version)
}

// WriteAtomic writes data to path via a temp file then rename, ensuring the
// destination is never partially written.
func WriteAtomic(path string, data []byte) error {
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
