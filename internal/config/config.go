package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

const (
	DefaultChannelsURL             = "http://channels-dvr:8089"
	DefaultExcludeSources          = "M3U-Tunarr,VIRTUAL,tunarr,virtual"
	DefaultPaddingStartSec         = 60
	DefaultPaddingEndSec           = 180
	MaxPaddingSec                  = 3600
	DefaultComskipTimeoutMin       = 30
	DefaultDVRWindowHours          = 168
	DefaultScanWindowHours         = 48
	DefaultAutoRecordMode          = AutoRecordOff
	DefaultAutoRecordMaxPerScan    = 5
	DefaultAutoRecordMaxPending    = 10
	AutoRecordOff                  = "off"
	AutoRecordMissing              = "missing"
	AutoRecordMissingAndUpgrades   = "missing_and_upgrades"
	AutoRecordReqOff               = "off"
	AutoRecordReqOnApprove         = "on_approve"
	AutoRecordReqFallback          = "fallback_after_delay"
	DefaultAutoRecordRequests      = AutoRecordReqOff
	DefaultRequestFallbackDelayMin = 30
	AutoCleanupOff                 = "off"
	AutoCleanupImported            = "imported"
	AutoCleanupImportedAndWatched  = "imported_and_watched"
	DefaultAutoCleanupMode         = AutoCleanupOff
	DefaultAutoCleanupAfterDays    = 7
)

// Config holds runtime configuration parsed from HolyArrs plugin env vars.
type Config struct {
	HolyArrsTarget          string
	HolyArrsToken           string
	DataDir                 string
	DVRFolder               string
	ChannelsURL             string
	ExcludeSources          []string
	PaddingStartSec         int
	PaddingEndSec           int
	AutoImportEnabled       bool
	WaitForComskip          bool
	ComskipTimeoutMin       int
	DVRWindowHours          int
	ScanWindowHours         int
	AutoRecordMode          string
	AutoRecordMaxPerScan    int
	AutoRecordMaxPending    int
	AutoRecordRequests      string
	RequestFallbackDelayMin int
	SyncWatchedToDVR        bool
	AutoCleanupMode         string
	AutoCleanupAfterDays    int
	PostImportWebhookURL    string
	Timezone                string
}

// Load reads environment variables provided by the HolyArrs Plugin Engine.
// Callers running in probe mode may omit HOLYARRS_PLUGIN_TARGET and TOKEN.
func Load(getenv func(string) string, requireHolyArrs bool) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	cfg := Config{
		HolyArrsTarget:          strings.TrimRight(strings.TrimSpace(getenv("HOLYARRS_PLUGIN_TARGET")), "/"),
		HolyArrsToken:           strings.TrimSpace(getenv("HOLYARRS_PLUGIN_TOKEN")),
		DataDir:                 strings.TrimSpace(getenv("HOLYARRS_PLUGIN_DATA")),
		DVRFolder:               strings.TrimSpace(getenv("HOLYARRS_PLUGIN_FOLDER_DVR")),
		ChannelsURL:             strings.TrimSpace(getenv("HOLYARRS_PLUGIN_SETTING_CHANNELS_URL")),
		PaddingStartSec:         DefaultPaddingStartSec,
		PaddingEndSec:           DefaultPaddingEndSec,
		WaitForComskip:          true,
		ComskipTimeoutMin:       DefaultComskipTimeoutMin,
		DVRWindowHours:          DefaultDVRWindowHours,
		ScanWindowHours:         DefaultScanWindowHours,
		AutoRecordMode:          DefaultAutoRecordMode,
		AutoRecordMaxPerScan:    DefaultAutoRecordMaxPerScan,
		AutoRecordMaxPending:    DefaultAutoRecordMaxPending,
		AutoRecordRequests:      DefaultAutoRecordRequests,
		RequestFallbackDelayMin: DefaultRequestFallbackDelayMin,
		AutoCleanupMode:         DefaultAutoCleanupMode,
		AutoCleanupAfterDays:    DefaultAutoCleanupAfterDays,
	}
	if cfg.ChannelsURL == "" {
		cfg.ChannelsURL = DefaultChannelsURL
	}
	cleanURL, err := ValidateBaseURL(cfg.ChannelsURL)
	if err != nil {
		return Config{}, fmt.Errorf("channels_url: %w", err)
	}
	cfg.ChannelsURL = cleanURL

	exclRaw := strings.TrimSpace(getenv("HOLYARRS_PLUGIN_SETTING_EXCLUDE_SOURCES"))
	if exclRaw == "" {
		exclRaw = DefaultExcludeSources
	}
	cfg.ExcludeSources = ParseCSV(exclRaw)

	if v := strings.TrimSpace(getenv("HOLYARRS_PLUGIN_SETTING_PADDING_START_SEC")); v != "" {
		n, err := parseClampedInt(v, 0, MaxPaddingSec)
		if err != nil {
			return Config{}, fmt.Errorf("padding_start_sec: %w", err)
		}
		cfg.PaddingStartSec = n
	}
	if v := strings.TrimSpace(getenv("HOLYARRS_PLUGIN_SETTING_PADDING_END_SEC")); v != "" {
		n, err := parseClampedInt(v, 0, MaxPaddingSec)
		if err != nil {
			return Config{}, fmt.Errorf("padding_end_sec: %w", err)
		}
		cfg.PaddingEndSec = n
	}
	if v := strings.TrimSpace(getenv("HOLYARRS_PLUGIN_SETTING_AUTO_IMPORT_ENABLED")); v != "" {
		cfg.AutoImportEnabled = parseBool(v)
	}
	if v := strings.TrimSpace(getenv("HOLYARRS_PLUGIN_SETTING_WAIT_FOR_COMSKIP")); v != "" {
		cfg.WaitForComskip = parseBool(v)
	}
	if v := strings.TrimSpace(getenv("HOLYARRS_PLUGIN_SETTING_COMSKIP_TIMEOUT_MIN")); v != "" {
		n, err := parseClampedInt(v, 1, 240)
		if err != nil {
			return Config{}, fmt.Errorf("comskip_timeout_min: %w", err)
		}
		cfg.ComskipTimeoutMin = n
	}
	if v := strings.TrimSpace(getenv("HOLYARRS_PLUGIN_SETTING_DVR_WINDOW_HOURS")); v != "" {
		n, err := parseClampedInt(v, 1, 336)
		if err != nil {
			return Config{}, fmt.Errorf("dvr_window_hours: %w", err)
		}
		cfg.DVRWindowHours = n
	}
	if v := strings.TrimSpace(getenv("HOLYARRS_PLUGIN_SETTING_SCAN_WINDOW_HOURS")); v != "" {
		n, err := parseClampedInt(v, 1, 168)
		if err != nil {
			return Config{}, fmt.Errorf("scan_window_hours: %w", err)
		}
		cfg.ScanWindowHours = n
	}
	if v := strings.ToLower(strings.TrimSpace(getenv("HOLYARRS_PLUGIN_SETTING_AUTO_RECORD_MODE"))); v != "" {
		switch v {
		case AutoRecordOff, AutoRecordMissing, AutoRecordMissingAndUpgrades:
			cfg.AutoRecordMode = v
		default:
			return Config{}, fmt.Errorf("auto_record_mode: invalid mode %q", v)
		}
	}
	if v := strings.TrimSpace(getenv("HOLYARRS_PLUGIN_SETTING_AUTO_RECORD_MAX_PER_SCAN")); v != "" {
		n, err := parseClampedInt(v, 1, 50)
		if err != nil {
			return Config{}, fmt.Errorf("auto_record_max_per_scan: %w", err)
		}
		cfg.AutoRecordMaxPerScan = n
	}
	if v := strings.TrimSpace(getenv("HOLYARRS_PLUGIN_SETTING_AUTO_RECORD_MAX_PENDING")); v != "" {
		n, err := parseClampedInt(v, 1, 100)
		if err != nil {
			return Config{}, fmt.Errorf("auto_record_max_pending: %w", err)
		}
		cfg.AutoRecordMaxPending = n
	}
	if v := strings.ToLower(strings.TrimSpace(getenv("HOLYARRS_PLUGIN_SETTING_AUTO_RECORD_REQUESTS"))); v != "" {
		switch v {
		case AutoRecordReqOff, AutoRecordReqOnApprove, AutoRecordReqFallback:
			cfg.AutoRecordRequests = v
		default:
			return Config{}, fmt.Errorf("auto_record_requests: invalid mode %q", v)
		}
	}
	if v := strings.TrimSpace(getenv("HOLYARRS_PLUGIN_SETTING_REQUEST_FALLBACK_DELAY_MIN")); v != "" {
		n, err := parseClampedInt(v, 5, 1440)
		if err != nil {
			return Config{}, fmt.Errorf("request_fallback_delay_min: %w", err)
		}
		cfg.RequestFallbackDelayMin = n
	}
	if v := strings.TrimSpace(getenv("HOLYARRS_PLUGIN_SETTING_SYNC_WATCHED_TO_DVR")); v != "" {
		cfg.SyncWatchedToDVR = parseBool(v)
	}
	if v := strings.ToLower(strings.TrimSpace(getenv("HOLYARRS_PLUGIN_SETTING_AUTO_CLEANUP_MODE"))); v != "" {
		switch v {
		case AutoCleanupOff, AutoCleanupImported, AutoCleanupImportedAndWatched:
			cfg.AutoCleanupMode = v
		default:
			return Config{}, fmt.Errorf("auto_cleanup_mode: invalid mode %q", v)
		}
	}
	if v := strings.TrimSpace(getenv("HOLYARRS_PLUGIN_SETTING_AUTO_CLEANUP_AFTER_DAYS")); v != "" {
		n, err := parseClampedInt(v, 1, 365)
		if err != nil {
			return Config{}, fmt.Errorf("auto_cleanup_after_days: %w", err)
		}
		cfg.AutoCleanupAfterDays = n
	}
	if v := strings.TrimSpace(getenv("HOLYARRS_PLUGIN_SETTING_POST_IMPORT_WEBHOOK_URL")); v != "" {
		cleanHook, err := ValidateBaseURL(v)
		if err != nil {
			return Config{}, fmt.Errorf("post_import_webhook_url: %w", err)
		}
		cfg.PostImportWebhookURL = cleanHook
	}
	if v := strings.TrimSpace(getenv("HOLYARRS_PLUGIN_SETTING_TIMEZONE")); v != "" {
		if _, err := time.LoadLocation(v); err != nil {
			return Config{}, fmt.Errorf("timezone: %w", err)
		}
		cfg.Timezone = v
	}

	if requireHolyArrs {
		if cfg.HolyArrsTarget == "" {
			return Config{}, errors.New("HOLYARRS_PLUGIN_TARGET is required")
		}
		targetURL, err := ValidateBaseURL(cfg.HolyArrsTarget)
		if err != nil {
			return Config{}, fmt.Errorf("HOLYARRS_PLUGIN_TARGET: %w", err)
		}
		cfg.HolyArrsTarget = targetURL
		if cfg.HolyArrsToken == "" {
			return Config{}, errors.New("HOLYARRS_PLUGIN_TOKEN is required")
		}
	}
	return cfg, nil
}

// Location returns the configured IANA timezone, or time.Local when unset.
func (c Config) Location() *time.Location {
	if c.Timezone != "" {
		if loc, err := time.LoadLocation(c.Timezone); err == nil {
			return loc
		}
	}
	return time.Local
}

// ValidateBaseURL accepts only plain http/https URLs with a host and no userinfo.
func ValidateBaseURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("invalid URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("scheme must be http or https")
	}
	if u.Host == "" || u.Hostname() == "" {
		return "", errors.New("host is required")
	}
	if u.User != nil {
		return "", errors.New("credentials in URL are not allowed")
	}
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/"), nil
}

// ParseCSV splits comma-separated tokens, trimming whitespace and dropping empties.
func ParseCSV(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func parseClampedInt(raw string, minVal, maxVal int) (int, error) {
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, fmt.Errorf("must be a number: %w", err)
	}
	n := int(f)
	if n < minVal {
		return minVal, nil
	}
	if n > maxVal {
		return maxVal, nil
	}
	return n, nil
}

func parseBool(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1", "yes", "on":
		return true
	default:
		return false
	}
}
