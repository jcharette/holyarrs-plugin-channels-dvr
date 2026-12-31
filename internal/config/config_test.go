package config

import (
	"slices"
	"testing"
)

func TestLoadDefaults(t *testing.T) {
	env := map[string]string{
		"HOLYARRS_PLUGIN_TARGET": "http://127.0.0.1:6262/",
		"HOLYARRS_PLUGIN_TOKEN":  "hap_test",
	}
	cfg, err := Load(func(k string) string { return env[k] }, true)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.ChannelsURL != DefaultChannelsURL {
		t.Fatalf("ChannelsURL = %q, want %q", cfg.ChannelsURL, DefaultChannelsURL)
	}
	if cfg.HolyArrsTarget != "http://127.0.0.1:6262" {
		t.Fatalf("HolyArrsTarget = %q", cfg.HolyArrsTarget)
	}
	if !slices.Equal(cfg.ExcludeSources, []string{"M3U-Tunarr", "VIRTUAL", "tunarr", "virtual"}) {
		t.Fatalf("ExcludeSources = %v", cfg.ExcludeSources)
	}
	if cfg.PaddingStartSec != DefaultPaddingStartSec || cfg.PaddingEndSec != DefaultPaddingEndSec {
		t.Fatalf("padding = (%d, %d)", cfg.PaddingStartSec, cfg.PaddingEndSec)
	}
	if cfg.AutoImportEnabled || !cfg.WaitForComskip || cfg.ComskipTimeoutMin != DefaultComskipTimeoutMin || cfg.DVRWindowHours != DefaultDVRWindowHours {
		t.Fatalf("unexpected slice2 defaults: %+v", cfg)
	}
	if cfg.ScanWindowHours != DefaultScanWindowHours || cfg.AutoRecordMode != AutoRecordOff || cfg.AutoRecordMaxPerScan != DefaultAutoRecordMaxPerScan || cfg.AutoRecordMaxPending != DefaultAutoRecordMaxPending {
		t.Fatalf("unexpected scanner defaults: %+v", cfg)
	}
	if cfg.AutoRecordRequests != AutoRecordReqOff || cfg.RequestFallbackDelayMin != DefaultRequestFallbackDelayMin {
		t.Fatalf("unexpected request defaults: mode=%q delay=%d", cfg.AutoRecordRequests, cfg.RequestFallbackDelayMin)
	}
	if cfg.SyncWatchedToDVR || cfg.AutoCleanupMode != AutoCleanupOff || cfg.AutoCleanupAfterDays != DefaultAutoCleanupAfterDays {
		t.Fatalf("unexpected cleanup defaults: sync=%v mode=%q days=%d", cfg.SyncWatchedToDVR, cfg.AutoCleanupMode, cfg.AutoCleanupAfterDays)
	}
}

func TestLoadCleanupAndWatchSettings(t *testing.T) {
	for _, mode := range []string{AutoCleanupOff, AutoCleanupImported, AutoCleanupImportedAndWatched} {
		env := map[string]string{
			"HOLYARRS_PLUGIN_SETTING_SYNC_WATCHED_TO_DVR":     "true",
			"HOLYARRS_PLUGIN_SETTING_AUTO_CLEANUP_MODE":       mode,
			"HOLYARRS_PLUGIN_SETTING_AUTO_CLEANUP_AFTER_DAYS": "0",
		}
		cfg, err := Load(func(k string) string { return env[k] }, false)
		if err != nil {
			t.Fatalf("Load(mode=%q) error = %v", mode, err)
		}
		if !cfg.SyncWatchedToDVR || cfg.AutoCleanupMode != mode || cfg.AutoCleanupAfterDays != 1 {
			t.Fatalf("mode=%q got (%v, %q, %d)", mode, cfg.SyncWatchedToDVR, cfg.AutoCleanupMode, cfg.AutoCleanupAfterDays)
		}
	}

	env := map[string]string{
		"HOLYARRS_PLUGIN_SETTING_AUTO_CLEANUP_AFTER_DAYS": "999",
	}
	cfg, err := Load(func(k string) string { return env[k] }, false)
	if err != nil {
		t.Fatalf("Load(high days) error = %v", err)
	}
	if cfg.AutoCleanupAfterDays != 365 {
		t.Fatalf("AutoCleanupAfterDays = %d, want 365", cfg.AutoCleanupAfterDays)
	}

	env["HOLYARRS_PLUGIN_SETTING_AUTO_CLEANUP_MODE"] = "nuclear"
	if _, err := Load(func(k string) string { return env[k] }, false); err == nil {
		t.Fatal("expected error for invalid auto_cleanup_mode")
	}
}

func TestLoadPostImportWebhookURL(t *testing.T) {
	env := map[string]string{}
	cfg, err := Load(func(k string) string { return env[k] }, false)
	if err != nil || cfg.PostImportWebhookURL != "" {
		t.Fatalf("expected empty default webhook, got %q err=%v", cfg.PostImportWebhookURL, err)
	}

	env["HOLYARRS_PLUGIN_SETTING_POST_IMPORT_WEBHOOK_URL"] = "http://hooks.local:9000/comskip/"
	cfg, err = Load(func(k string) string { return env[k] }, false)
	if err != nil || cfg.PostImportWebhookURL != "http://hooks.local:9000/comskip" {
		t.Fatalf("expected clean webhook URL, got %q err=%v", cfg.PostImportWebhookURL, err)
	}

	for _, bad := range []string{"ftp://hooks.local/cb", "http://user:pass@hooks.local/cb"} {
		env["HOLYARRS_PLUGIN_SETTING_POST_IMPORT_WEBHOOK_URL"] = bad
		if _, err := Load(func(k string) string { return env[k] }, false); err == nil {
			t.Fatalf("expected error for invalid webhook URL %q", bad)
		}
	}
}

func TestLoadRequestSettings(t *testing.T) {
	for _, mode := range []string{AutoRecordReqOff, AutoRecordReqOnApprove, AutoRecordReqFallback} {
		env := map[string]string{
			"HOLYARRS_PLUGIN_SETTING_AUTO_RECORD_REQUESTS":       mode,
			"HOLYARRS_PLUGIN_SETTING_REQUEST_FALLBACK_DELAY_MIN": "1",
		}
		cfg, err := Load(func(k string) string { return env[k] }, false)
		if err != nil {
			t.Fatalf("Load(mode=%q) error = %v", mode, err)
		}
		if cfg.AutoRecordRequests != mode || cfg.RequestFallbackDelayMin != 5 {
			t.Fatalf("mode=%q got (%q, %d), want (%q, 5)", mode, cfg.AutoRecordRequests, cfg.RequestFallbackDelayMin, mode)
		}
	}

	env := map[string]string{
		"HOLYARRS_PLUGIN_SETTING_REQUEST_FALLBACK_DELAY_MIN": "9999",
	}
	cfg, err := Load(func(k string) string { return env[k] }, false)
	if err != nil {
		t.Fatalf("Load(high delay) error = %v", err)
	}
	if cfg.RequestFallbackDelayMin != 1440 {
		t.Fatalf("RequestFallbackDelayMin = %d, want 1440", cfg.RequestFallbackDelayMin)
	}

	env["HOLYARRS_PLUGIN_SETTING_AUTO_RECORD_REQUESTS"] = "invalid"
	if _, err := Load(func(k string) string { return env[k] }, false); err == nil {
		t.Fatal("expected error for invalid auto_record_requests")
	}
}

func TestLoadScannerSettings(t *testing.T) {
	env := map[string]string{
		"HOLYARRS_PLUGIN_SETTING_SCAN_WINDOW_HOURS":        "200",
		"HOLYARRS_PLUGIN_SETTING_AUTO_RECORD_MODE":         "missing_and_upgrades",
		"HOLYARRS_PLUGIN_SETTING_AUTO_RECORD_MAX_PER_SCAN": "0",
		"HOLYARRS_PLUGIN_SETTING_AUTO_RECORD_MAX_PENDING":  "500",
	}
	cfg, err := Load(func(k string) string { return env[k] }, false)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.ScanWindowHours != 168 || cfg.AutoRecordMode != AutoRecordMissingAndUpgrades || cfg.AutoRecordMaxPerScan != 1 || cfg.AutoRecordMaxPending != 100 {
		t.Fatalf("unexpected scanner values: %+v", cfg)
	}

	env["HOLYARRS_PLUGIN_SETTING_AUTO_RECORD_MODE"] = "everything"
	if _, err := Load(func(k string) string { return env[k] }, false); err == nil {
		t.Fatal("expected error for invalid auto_record_mode")
	}
}

func TestLoadSlice2Settings(t *testing.T) {
	env := map[string]string{
		"HOLYARRS_PLUGIN_FOLDER_DVR":                  "/data/pool/DVR",
		"HOLYARRS_PLUGIN_SETTING_AUTO_IMPORT_ENABLED": "true",
		"HOLYARRS_PLUGIN_SETTING_WAIT_FOR_COMSKIP":    "false",
		"HOLYARRS_PLUGIN_SETTING_COMSKIP_TIMEOUT_MIN": "500",
		"HOLYARRS_PLUGIN_SETTING_DVR_WINDOW_HOURS":    "0",
	}
	cfg, err := Load(func(k string) string { return env[k] }, false)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.DVRFolder != "/data/pool/DVR" || !cfg.AutoImportEnabled || cfg.WaitForComskip {
		t.Fatalf("unexpected slice2 values: %+v", cfg)
	}
	if cfg.ComskipTimeoutMin != 240 || cfg.DVRWindowHours != 1 {
		t.Fatalf("clamping failed: timeout=%d window=%d", cfg.ComskipTimeoutMin, cfg.DVRWindowHours)
	}
}

func TestLoadClampsAndValidates(t *testing.T) {
	env := map[string]string{
		"HOLYARRS_PLUGIN_SETTING_CHANNELS_URL":      "http://dvr.local:8089/",
		"HOLYARRS_PLUGIN_SETTING_PADDING_START_SEC": "-10",
		"HOLYARRS_PLUGIN_SETTING_PADDING_END_SEC":   "99999",
		"HOLYARRS_PLUGIN_SETTING_EXCLUDE_SOURCES":   " a , , b ",
	}
	cfg, err := Load(func(k string) string { return env[k] }, false)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.ChannelsURL != "http://dvr.local:8089" {
		t.Fatalf("ChannelsURL = %q", cfg.ChannelsURL)
	}
	if cfg.PaddingStartSec != 0 || cfg.PaddingEndSec != MaxPaddingSec {
		t.Fatalf("padding = (%d, %d), want (0, %d)", cfg.PaddingStartSec, cfg.PaddingEndSec, MaxPaddingSec)
	}
	if !slices.Equal(cfg.ExcludeSources, []string{"a", "b"}) {
		t.Fatalf("ExcludeSources = %v", cfg.ExcludeSources)
	}

	for _, bad := range []string{"ftp://host:8089", "http://user:pass@host:8089", "not-a-url"} {
		if _, err := ValidateBaseURL(bad); err == nil {
			t.Errorf("ValidateBaseURL(%q) expected error", bad)
		}
	}
}

func TestLoadTimezone(t *testing.T) {
	env := map[string]string{"HOLYARRS_PLUGIN_SETTING_TIMEZONE": "America/New_York"}
	cfg, err := Load(func(k string) string { return env[k] }, false)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Timezone != "America/New_York" || cfg.Location().String() != "America/New_York" {
		t.Fatalf("unexpected timezone: %q (%v)", cfg.Timezone, cfg.Location())
	}

	env["HOLYARRS_PLUGIN_SETTING_TIMEZONE"] = "Mars/Olympus_Mons"
	if _, err := Load(func(k string) string { return env[k] }, false); err == nil {
		t.Fatal("expected error for invalid timezone")
	}
}
