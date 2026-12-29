package settings

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

const maxEnvBackups = 5

var envFileMu sync.Mutex

// SyncStatus reports the result of projecting runtime overrides to DIFFOTTER_ENV_FILE.
type SyncStatus struct {
	State  string `json:"state"` // synced | drifted | pending | disabled | error
	Path   string `json:"path,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// DriftEntry describes one key whose managed ENV entry differs from the override.
type DriftEntry struct {
	Key          string `json:"key"`
	EnvVar       string `json:"envVar"`
	Secret       bool   `json:"secret,omitempty"`
	OverrideVal  string `json:"overrideValue,omitempty"`
	ManagedValue string `json:"managedValue,omitempty"`
	Kind         string `json:"kind"` // missing | mismatch | unmanaged_removed
}

// ReadEnvFile parses key=value pairs from a managed ENV file. It refuses
// symlinks to prevent path redirection attacks.
func ReadEnvFile(path string) (map[string]string, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]string{}, nil
		}
		return nil, err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("refusing symlink env file %s", path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		v = strings.Trim(v, `"'`)
		if k != "" {
			out[k] = v
		}
	}
	return out, sc.Err()
}

// DiffManagedEnv computes drift between persisted overrides and the managed ENV file.
func DiffManagedEnv(path string, overrides map[string]string) ([]DriftEntry, SyncStatus) {
	if strings.TrimSpace(path) == "" {
		return nil, SyncStatus{State: "disabled", Reason: "no managed ENV file configured"}
	}
	managed, err := ReadEnvFile(path)
	if err != nil {
		return nil, SyncStatus{State: "error", Path: path, Reason: err.Error()}
	}
	var drift []DriftEntry
	for _, f := range Registry() {
		if f.BootstrapOnly {
			continue
		}
		ov, hasOv := overrides[f.Key]
		mv, hasMv := managed[f.EnvVar]
		switch {
		case hasOv && !hasMv:
			entry := DriftEntry{Key: f.Key, EnvVar: f.EnvVar, Secret: f.Secret, Kind: "missing"}
			if !f.Secret {
				entry.OverrideVal = ov
			}
			drift = append(drift, entry)
		case hasOv && hasMv && mv != ov:
			entry := DriftEntry{Key: f.Key, EnvVar: f.EnvVar, Secret: f.Secret, Kind: "mismatch"}
			if !f.Secret {
				entry.OverrideVal = ov
				entry.ManagedValue = mv
			}
			drift = append(drift, entry)
		case !hasOv && hasMv:
			// Managed file still carries a value after override was unset;
			// note it for sync cleanup.
			entry := DriftEntry{Key: f.Key, EnvVar: f.EnvVar, Secret: f.Secret, Kind: "unmanaged_removed"}
			if !f.Secret {
				entry.ManagedValue = mv
			}
			drift = append(drift, entry)
		}
	}
	if len(drift) > 0 {
		return drift, SyncStatus{State: "drifted", Path: path, Reason: fmt.Sprintf("%d key(s) differ from persisted overrides", len(drift))}
	}
	return nil, SyncStatus{State: "synced", Path: path}
}

// SyncManagedEnv atomically projects persisted overrides into path (mode 0600,
// fsync + rename, flock, symlink refusal, comments/order/unmanaged keys
// preserved, bounded timestamped backups).
func SyncManagedEnv(path string, overrides map[string]string) SyncStatus {
	if strings.TrimSpace(path) == "" {
		return SyncStatus{State: "disabled", Reason: "no managed ENV file configured"}
	}
	envFileMu.Lock()
	defer envFileMu.Unlock()

	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return SyncStatus{State: "error", Path: path, Reason: "refusing symlink target"}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return SyncStatus{State: "error", Path: path, Reason: err.Error()}
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return SyncStatus{State: "error", Path: path, Reason: "cannot create directory: " + err.Error()}
	}

	lockPath := path + ".lock"
	lockFile, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return SyncStatus{State: "error", Path: path, Reason: "lock failed: " + err.Error()}
	}
	defer func() {
		_ = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN)
		_ = lockFile.Close()
	}()
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX); err != nil {
		return SyncStatus{State: "error", Path: path, Reason: "flock failed: " + err.Error()}
	}

	ownedEnv := map[string]FieldSchema{}
	desired := map[string]string{}
	for _, f := range Registry() {
		if f.BootstrapOnly {
			continue
		}
		ownedEnv[f.EnvVar] = f
		if v, ok := overrides[f.Key]; ok {
			desired[f.EnvVar] = v
		}
	}

	var existing []string
	if raw, err := os.ReadFile(path); err == nil {
		existing = strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
		// Keep a bounded backup before rewriting.
		bak := fmt.Sprintf("%s.bak-%s", path, time.Now().UTC().Format("20060102T150405.000Z"))
		_ = os.WriteFile(bak, raw, 0o600)
		pruneEnvBackups(path)
	}

	written := map[string]bool{}
	var outLines []string
	for i, line := range existing {
		if i == len(existing)-1 && line == "" {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			outLines = append(outLines, line)
			continue
		}
		k, _, ok := strings.Cut(trimmed, "=")
		k = strings.TrimSpace(k)
		if !ok {
			outLines = append(outLines, line)
			continue
		}
		if _, isOwned := ownedEnv[k]; !isOwned {
			outLines = append(outLines, line)
			continue
		}
		if val, want := desired[k]; want {
			outLines = append(outLines, k+"="+formatEnvValue(val))
			written[k] = true
		}
		// Owned keys whose override was unset are removed from the managed file.
	}

	var remaining []string
	for k := range desired {
		if !written[k] {
			remaining = append(remaining, k)
		}
	}
	sort.Strings(remaining)
	for _, k := range remaining {
		outLines = append(outLines, k+"="+formatEnvValue(desired[k]))
	}

	content := strings.Join(outLines, "\n") + "\n"
	tmp, err := os.CreateTemp(dir, ".operator.env.tmp-*")
	if err != nil {
		return SyncStatus{State: "error", Path: path, Reason: "temp file failed: " + err.Error()}
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = tmp.Close(); _ = os.Remove(tmpPath) }
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		cleanup()
		return SyncStatus{State: "error", Path: path, Reason: "chmod failed: " + err.Error()}
	}
	if _, err := tmp.WriteString(content); err != nil {
		cleanup()
		return SyncStatus{State: "error", Path: path, Reason: "write failed: " + err.Error()}
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return SyncStatus{State: "error", Path: path, Reason: "fsync failed: " + err.Error()}
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return SyncStatus{State: "error", Path: path, Reason: "close failed: " + err.Error()}
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return SyncStatus{State: "error", Path: path, Reason: "rename failed: " + err.Error()}
	}
	return SyncStatus{State: "synced", Path: path}
}

func formatEnvValue(v string) string {
	if strings.ContainsAny(v, " \t#\"'") {
		return `"` + strings.ReplaceAll(strings.ReplaceAll(v, `\`, `\\`), `"`, `\"`) + `"`
	}
	return v
}

func pruneEnvBackups(path string) {
	matches, err := filepath.Glob(path + ".bak-*")
	if err != nil || len(matches) <= maxEnvBackups {
		return
	}
	sort.Strings(matches)
	for _, old := range matches[:len(matches)-maxEnvBackups] {
		_ = os.Remove(old)
	}
}
