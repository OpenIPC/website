// Package config reads the service's settings from the environment.
//
// Every setting is an environment variable because that is how the host hands
// secrets to containers (/srv/www/.env.prod, format: raw). There is no config
// file and no library: a missing required value is a startup error naming it.
package config

import (
	"encoding/hex"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	DatabaseURL string
	Listen      string
	LogLevel    string

	// Web role.
	WallRoot       string   // where wall/<public_id>/{main.heif,thumb.heif,main.jpg} live; the frame socket reads the same tree
	WallGrantKey   []byte   // WALL_GRANT_KEY, hex: signs the wall's frame grants
	CameraTokenKey string   // CAMERA_TOKEN_KEY, raw: camera tokens are HMAC-SHA256 over it
	MACBlacklist   []string // SNAPSHOT_MAC_BLACKLIST
	IPWhitelist    []string // SNAPSHOT_IP_WHITELIST
	VariantWorkers int
	FFmpegBin      string // decodes each uploaded keyframe once before it is published
	Shadow         bool   // a mirror of production traffic: log decisions, write only its own store
	GrantsDisabled bool   // WALL_GRANTS_DISABLED=1: the frame socket serves without grants (the emergency switch)
	SnapshotMaxAge time.Duration
	BoardsRoot     string // the board catalogue's files, served by nginx at /board-files/
	// StaticRoot is the static bundle nginx serves, read only: a board's page
	// is its shell there, filled in (internal/boards/page.go).
	StaticRoot string
	// Owner reports' files, content-addressed and written once; never inside
	// BoardsRoot, and not the analytics' /srv/www/shared/reports either
	// (internal/reports). Served only through the web role, which
	// hands a published file to nginx's internal location ReportsAccelPrefix.
	ReportsRoot        string
	ReportsAccelPrefix string
	// Samples cameras sent to train their models on (internal/samples):
	// private, beside the other roots and inside none of them, served only to
	// maintainers through the web role.
	SamplesRoot string
	// The OpenIPC Club (internal/club): where its links point, and each way
	// in, which works only when configured.
	ClubSiteURL        string   // CLUB_SITE_URL: https://openipc.org, https://dev.openipc.org
	ClubMirrorOrigins  []string // CLUB_MIRROR_ORIGINS: the mirrors whose pages may post to the club
	TelegramBotToken   string   // TELEGRAM_BOT_TOKEN, from @BotFather; one bot per environment
	GitHubClientID     string   // GITHUB_OAUTH_CLIENT_ID
	GitHubClientSecret string   // GITHUB_OAUTH_CLIENT_SECRET
	ClubMaintainerOrg  string   // CLUB_MAINTAINER_ORG: its members review; OpenIPC
	ClubMaintainers    []string // CLUB_MAINTAINERS: member ids that review without it
	SMTPAddr           string   // CLUB_SMTP_ADDR host:port, a relay openipc.org's SPF names
	SMTPUser           string   // CLUB_SMTP_USER
	SMTPPassword       string   // CLUB_SMTP_PASSWORD
	MailFrom           string   // CLUB_MAIL_FROM
	// ipctool's builds, pushed by its release job and served by nginx over
	// plain HTTP at http://openipc.org/<name> (internal/tools); the NFS role
	// exports the same directory read-only.
	ToolsRoot string

	// NFS role: the portmapper's and NFS's addresses (UDP and TCP both).
	NFSAddr     string
	PortmapAddr string

	// Firmware role.
	CatalogueDir        string
	ReleaseCacheRoot    string // tarballs, keyed by digest
	FirmwareCacheRoot   string // assembled images
	FirmwareAccelPrefix string // the nginx internal location that aliases FirmwareCacheRoot
	FirmwareCacheMax    int64  // bytes; a backstop, not the eviction policy
	BuildsPerMinute     int
	DownloadBase        string
	BuilderBase         string
	// SymbolsBase is where majestic's CI publishes each build's executable
	// and debuginfo by build-id, for symbolizing its crashes.
	SymbolsBase string

	// Share role.
	ShareOrigins    []string // SHARE_ORIGINS: host patterns a page's WebSocket may come from
	ShareSTUN       []string // SHARE_STUN_URLS
	ShareTURN       []string // SHARE_TURN_URLS
	ShareTURNSecret []byte   // SHARE_TURN_SECRET, raw: coturn's static-auth-secret
}

// Load reads everything; Require checks what a given command needs.
func Load() (*Config, error) {
	c := &Config{
		DatabaseURL:         os.Getenv("DATABASE_URL"),
		Listen:              os.Getenv("LISTEN"),
		LogLevel:            str("LOG_LEVEL", "info"),
		WallRoot:            str("WALL_ROOT", "/srv/wall"),
		CameraTokenKey:      os.Getenv("CAMERA_TOKEN_KEY"),
		MACBlacklist:        list("SNAPSHOT_MAC_BLACKLIST"),
		IPWhitelist:         list("SNAPSHOT_IP_WHITELIST"),
		VariantWorkers:      num("VARIANT_WORKERS", 2),
		FFmpegBin:           str("FFMPEG_BIN", "ffmpeg"),
		Shadow:              os.Getenv("SHADOW") == "1",
		GrantsDisabled:      os.Getenv("WALL_GRANTS_DISABLED") == "1",
		SnapshotMaxAge:      48 * time.Hour,
		BoardsRoot:          str("BOARDS_ROOT", "/srv/boards"),
		StaticRoot:          str("STATIC_ROOT", "/srv/static/current"),
		ReportsRoot:         str("REPORTS_ROOT", "/srv/owner-reports"),
		ReportsAccelPrefix:  str("REPORTS_ACCEL_PREFIX", "/report-files/"),
		SamplesRoot:         str("SAMPLES_ROOT", "/srv/samples"),
		ToolsRoot:           str("TOOLS_ROOT", "/srv/tools"),
		ClubSiteURL:         strings.TrimSuffix(str("CLUB_SITE_URL", "https://openipc.org"), "/"),
		ClubMirrorOrigins:   listOr("CLUB_MIRROR_ORIGINS", mirrorOrigins),
		TelegramBotToken:    os.Getenv("TELEGRAM_BOT_TOKEN"),
		GitHubClientID:      os.Getenv("GITHUB_OAUTH_CLIENT_ID"),
		GitHubClientSecret:  os.Getenv("GITHUB_OAUTH_CLIENT_SECRET"),
		ClubMaintainerOrg:   str("CLUB_MAINTAINER_ORG", "OpenIPC"),
		ClubMaintainers:     list("CLUB_MAINTAINERS"),
		SMTPAddr:            os.Getenv("CLUB_SMTP_ADDR"),
		SMTPUser:            os.Getenv("CLUB_SMTP_USER"),
		SMTPPassword:        os.Getenv("CLUB_SMTP_PASSWORD"),
		MailFrom:            str("CLUB_MAIL_FROM", "OpenIPC <noreply@openipc.org>"),
		NFSAddr:             str("NFS_ADDR", ":2049"),
		PortmapAddr:         str("PORTMAP_ADDR", ":111"),
		CatalogueDir:        str("CATALOGUE_DIR", "/app/catalogue"),
		ReleaseCacheRoot:    str("RELEASE_CACHE_ROOT", "/srv/release-cache"),
		FirmwareCacheRoot:   str("FIRMWARE_CACHE_ROOT", "/srv/firmware"),
		FirmwareAccelPrefix: str("FIRMWARE_ACCEL_PREFIX", "/firmware-cache/"),
		FirmwareCacheMax:    int64(num("FIRMWARE_CACHE_MAX_MB", 4096)) << 20,
		BuildsPerMinute:     num("FIRMWARE_BUILDS_PER_MINUTE", 6),
		DownloadBase:        str("RELEASE_DOWNLOAD_BASE", "https://github.com/OpenIPC/firmware/releases/download"),
		BuilderBase:         str("BUILDER_DOWNLOAD_BASE", "https://github.com/OpenIPC/builder/releases/download"),
		SymbolsBase:         str("MAJESTIC_SYMBOLS_BASE", "https://openipc.s3.eu-west-1.amazonaws.com/buildid"),
		ShareOrigins:        listOr("SHARE_ORIGINS", []string{"*.share.openipc.cloud"}),
		ShareSTUN:           listOr("SHARE_STUN_URLS", []string{"stun:stun.cloudflare.com:3478"}),
		ShareTURN:           list("SHARE_TURN_URLS"),
		ShareTURNSecret:     []byte(os.Getenv("SHARE_TURN_SECRET")),
	}
	if raw := os.Getenv("WALL_GRANT_KEY"); raw != "" {
		key, err := hex.DecodeString(strings.TrimSpace(raw))
		if err != nil || len(key) != 64 {
			return nil, fmt.Errorf("WALL_GRANT_KEY must be 128 hex characters (64 bytes)")
		}
		c.WallGrantKey = key
	}
	return c, nil
}

// RequireDatabase is for every command that touches PostgreSQL.
func (c *Config) RequireDatabase() error {
	if c.DatabaseURL == "" {
		return fmt.Errorf("DATABASE_URL is not set")
	}
	return nil
}

// RequireWeb is what `serve --role web` cannot start without. A missing grant
// key would mint grants the frame socket refuses -- a blank wall with no error
// anywhere -- so it is a startup failure, not a default.
func (c *Config) RequireWeb() error {
	if err := c.RequireDatabase(); err != nil {
		return err
	}
	if c.WallGrantKey == nil {
		return fmt.Errorf("WALL_GRANT_KEY is not set")
	}
	if c.CameraTokenKey == "" {
		return fmt.Errorf("CAMERA_TOKEN_KEY is not set")
	}
	return nil
}

// mirrorOrigins are the names deploy/nginx/mirrors/README.md lists as
// proxying the site. The origin sends Russian networks to openipc.ru, so a
// reader there posts to the club from the mirror's page.
var mirrorOrigins = []string{"https://openipc.ru", "https://xn--e1agocfd3c.xn--p1ai", "https://openipc.kz", "https://openipc.cloud"}

func str(name, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return fallback
}

func num(name string, fallback int) int {
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv(name))); err == nil && v > 0 {
		return v
	}
	return fallback
}

// list reads a comma-separated list. Set but empty is an empty list, which is
// how a test server says "nothing here".
func list(name string) []string {
	var out []string
	for _, item := range strings.Split(os.Getenv(name), ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func listOr(name string, fallback []string) []string {
	if l := list(name); len(l) > 0 {
		return l
	}
	return fallback
}
