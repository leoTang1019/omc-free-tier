package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/omc-community/omc-workbuddy-oauth/automation"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

var (
	automationMu               sync.Mutex
	automationEngine           *automation.Engine
	automationCredentialSource automation.CredentialSource = hostCredentialSource{}
	automationEngineOptions    automation.Options
)

func hostAutomationLog(level, format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	_ = hostRPC("host.log", map[string]any{"level": level, "message": message}, nil)
}

func automationStateDirForAuthDir(authDir string) string {
	authDir = strings.TrimSpace(authDir)
	if authDir == "" {
		return ""
	}
	return filepath.Join(authDir, "automation")
}

func newAutomationEngineLocked() (*automation.Engine, error) {
	opts := automationEngineOptions
	if opts.Logger == nil {
		opts.Logger = hostAutomationLog
	}
	if opts.DefaultStateDir == "" {
		if dir := automationStateDirForAuthDir(knownAuthDir()); dir != "" {
			opts.DefaultStateDir = dir
		}
	}
	engine, err := automation.NewEngine(automationCredentialSource, []automation.Provider{&workbuddyAutomationProvider{}}, opts)
	if err != nil {
		return nil, err
	}
	cfg := getConfig().automationResolved
	if err := engine.Configure(cfg); err != nil {
		return nil, err
	}
	return engine, nil
}

// applyAutomationConfig is called by configure() whenever the plugin
// configuration is validated. The engine is created lazily so the default
// (automation disabled) plugin stays completely idle and side-effect free.
func applyAutomationConfig(cfg automation.Config) {
	automationMu.Lock()
	defer automationMu.Unlock()
	if automationEngine == nil {
		if !cfg.Enabled {
			return
		}
		engine, err := newAutomationEngineLocked()
		if err != nil {
			hostAutomationLog("warn", "automation: engine initialization failed: %v", err)
			return
		}
		automationEngine = engine
	}
	if err := automationEngine.Configure(cfg); err != nil {
		hostAutomationLog("warn", "automation: apply configuration failed: %v", err)
		return
	}
	if cfg.Enabled {
		automationEngine.Trigger()
	}
}

func automationEngineForAPI() (*automation.Engine, error) {
	automationMu.Lock()
	defer automationMu.Unlock()
	if automationEngine != nil {
		return automationEngine, nil
	}
	engine, err := newAutomationEngineLocked()
	if err != nil {
		return nil, err
	}
	automationEngine = engine
	return engine, nil
}

func automationOnAuthDir(dir string) {
	stateDir := automationStateDirForAuthDir(dir)
	if stateDir == "" {
		return
	}
	automationMu.Lock()
	engine := automationEngine
	automationMu.Unlock()
	if engine == nil {
		return
	}
	if err := engine.SetStateDir(stateDir); err != nil {
		hostAutomationLog("warn", "automation: set state directory failed: %v", err)
	}
}

func stopAutomationEngine() {
	automationMu.Lock()
	engine := automationEngine
	automationEngine = nil
	automationMu.Unlock()
	if engine == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := engine.Stop(ctx); err != nil {
		hostAutomationLog("warn", "automation: stop timed out: %v", err)
	}
}

// hostCredentialSource bridges the generic engine to CPA's host auth
// callbacks. Those callbacks do not require an active RPC callback context,
// which is what lets the background scheduler use them on a cloud server.
type hostCredentialSource struct{}

func (hostCredentialSource) List(ctx context.Context) ([]automation.Credential, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var resp struct {
		Files []pluginapi.HostAuthFileEntry `json:"files"`
	}
	hostErr := hostRPC("host.auth.list", map[string]any{}, &resp)
	if hostErr == nil {
		out := make([]automation.Credential, 0, len(resp.Files))
		for _, entry := range resp.Files {
			provider := strings.TrimSpace(entry.Provider)
			if provider == "" {
				provider = strings.TrimSpace(entry.Type)
			}
			typ := strings.TrimSpace(entry.Type)
			if typ == "" {
				typ = provider
			}
			if provider == "" && typ == "" {
				continue
			}
			out = append(out, automation.Credential{
				Provider:  provider,
				AuthID:    entry.ID,
				AuthIndex: entry.AuthIndex,
				Name:      entry.Name,
				Label:     entry.Label,
				Type:      typ,
				Disabled:  entry.Disabled || strings.EqualFold(strings.TrimSpace(entry.Status), "disabled"),
			})
		}
		return out, nil
	}
	// The host may not have finished initializing its auth manager yet (or a
	// test harness may have no C host). Fall back to the auth directory when
	// CPA has already told us where it is.
	if dir := knownAuthDir(); dir != "" {
		return listAuthCredentialsFromDisk(dir)
	}
	return nil, hostErr
}

func listAuthCredentialsFromDisk(dir string) ([]automation.Credential, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]automation.Credential, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".json") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		raw, errRead := os.ReadFile(path)
		if errRead != nil {
			continue
		}
		var probe struct {
			Type  string `json:"type"`
			Email string `json:"email"`
		}
		if json.Unmarshal(raw, &probe) != nil || strings.TrimSpace(probe.Type) == "" {
			continue
		}
		label := strings.TrimSpace(probe.Email)
		out = append(out, automation.Credential{
			Provider: strings.TrimSpace(probe.Type),
			Type:     strings.TrimSpace(probe.Type),
			AuthID:   entry.Name(),
			Name:     entry.Name(),
			Label:    label,
			Raw:      raw,
		})
	}
	return out, nil
}

func (hostCredentialSource) Load(ctx context.Context, cred automation.Credential) (automation.Credential, error) {
	if err := ctx.Err(); err != nil {
		return cred, err
	}
	if len(cred.Raw) > 0 {
		return cred, nil
	}
	var loadErr error
	if strings.TrimSpace(cred.AuthIndex) != "" {
		var resp struct {
			AuthIndex string          `json:"auth_index"`
			Name      string          `json:"name"`
			Path      string          `json:"path"`
			JSON      json.RawMessage `json:"json"`
		}
		loadErr = hostRPC("host.auth.get", map[string]any{"auth_index": cred.AuthIndex}, &resp)
		if loadErr == nil && len(resp.JSON) > 0 && string(resp.JSON) != "null" {
			cred.Raw = append([]byte(nil), resp.JSON...)
			if cred.Name == "" {
				cred.Name = resp.Name
			}
			return cred, nil
		}
		if loadErr == nil {
			loadErr = errors.New("host returned an empty credential")
		}
	}
	for _, name := range []string{cred.Name, cred.AuthID} {
		name = strings.TrimSpace(name)
		if name == "" || filepath.Base(name) != name {
			continue
		}
		if dir := knownAuthDir(); dir != "" {
			if raw, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
				cred.Raw = raw
				return cred, nil
			}
		}
	}
	if loadErr == nil {
		loadErr = errors.New("credential is unavailable")
	}
	return cred, loadErr
}

func (hostCredentialSource) Save(ctx context.Context, cred automation.Credential, raw []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	name := strings.TrimSpace(cred.Name)
	if !strings.HasSuffix(strings.ToLower(name), ".json") {
		name = strings.TrimSpace(cred.AuthID)
	}
	if name == "" || !strings.HasSuffix(strings.ToLower(name), ".json") || filepath.Base(name) != name {
		return errors.New("credential has no writable auth file name")
	}
	var resp pluginapi.HostAuthSaveResponse
	hostErr := hostRPC("host.auth.save", pluginapi.HostAuthSaveRequest{Name: name, JSON: json.RawMessage(raw)}, &resp)
	if hostErr == nil {
		return nil
	}
	dir := knownAuthDir()
	if dir == "" {
		return hostErr
	}
	if err := writePrivateFileAtomic(filepath.Join(dir, name), raw, 0o600); err != nil {
		return fmt.Errorf("host save failed (%v); disk fallback failed: %w", hostErr, err)
	}
	return nil
}

func writePrivateFileAtomic(path string, raw []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".auth-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		_ = tmp.Close()
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	_ = tmp.Chmod(mode)
	if _, err = tmp.Write(raw); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(tmpName, path); err != nil {
		if removeErr := os.Remove(path); removeErr == nil || os.IsNotExist(removeErr) {
			if err = os.Rename(tmpName, path); err == nil {
				cleanup = false
				return nil
			}
		}
		return err
	}
	cleanup = false
	return nil
}
