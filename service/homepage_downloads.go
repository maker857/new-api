package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const (
	homepageDownloadsCacheTTL      = 12 * time.Hour
	defaultPonyofishSyncMinutes    = 30
	defaultClientSyncMinutes       = 720
	minHomepageDownloadSyncMinutes = 5
	maxHomepageDownloadSyncMinutes = 7 * 24 * 60
	// A failed lookup with nothing cached is retried sooner so one outage or
	// rate-limited window does not hide the packages for the full cache TTL.
	homepageDownloadsRetryTTL       = 5 * time.Minute
	homepageDownloadTransferTimeout = 30 * time.Minute
)

var (
	ErrHomepageDownloadNotFound = errors.New("homepage download not found")
	ErrHomepageDownloadsClosed  = errors.New("homepage downloads are disabled")
)

var homepageDownloadProviders = []string{"ponyofish", "claude", "codex", "antigravity"}

type HomepageDownload struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	URL   string `json:"url"`
}

type HomepageDownloads struct {
	Ponyofish        []HomepageDownload `json:"ponyofish,omitempty"`
	PonyofishVersion string             `json:"ponyofish_version,omitempty"`
	Antigravity      []HomepageDownload `json:"antigravity,omitempty"`
}

type HomepageDownloadToolStatus struct {
	Provider        string             `json:"provider"`
	Version         string             `json:"version,omitempty"`
	IntervalMinutes int                `json:"interval_minutes"`
	LastCheckedAt   *time.Time         `json:"last_checked_at,omitempty"`
	LastSyncedAt    *time.Time         `json:"last_synced_at,omitempty"`
	Syncing         bool               `json:"syncing"`
	LastError       string             `json:"last_error,omitempty"`
	CachedFiles     int                `json:"cached_files"`
	TotalFiles      int                `json:"total_files"`
	DownloadURLs    []HomepageDownload `json:"download_urls,omitempty"`
}

type HomepageDownloadSyncStatus struct {
	Enabled      bool                         `json:"enabled"`
	DownloadMode string                       `json:"download_mode"`
	Tools        []HomepageDownloadToolStatus `json:"tools"`
}

type ponyofishRelease struct {
	Version     string
	Tag         string
	ExeURL      string
	ExeFilename string
	ManifestURL string
}

type homepageDownloadSyncState struct {
	sync.Mutex
	lastChecked map[string]time.Time
	lastSynced  map[string]time.Time
	lastError   map[string]string
	syncing     map[string]bool
	started     bool
}

type homepageStyleOption struct {
	Style               string         `json:"style"`
	DownloadMode        string         `json:"downloadMode"`
	DownloadSyncMinutes map[string]int `json:"downloadSyncMinutes,omitempty"`
}

type HomepageDownloadFile struct {
	File               *os.File
	Stream             io.ReadCloser
	ContentLength      int64
	Filename           string
	ContentDisposition string
	ContentType        string
	ETag               string
	ModTime            time.Time
}

func (f *HomepageDownloadFile) Close() error {
	if f == nil {
		return nil
	}
	if f.File != nil {
		return f.File.Close()
	}
	if f.Stream != nil {
		return f.Stream.Close()
	}
	return nil
}

type homepageDownloadsCache struct {
	sync.Mutex
	ponyofish          *ponyofishRelease
	ponyofishPackages  []HomepageDownload
	ponyofishExpiresAt time.Time
	antigravity        []HomepageDownload
	antigravityExpAt   time.Time
}

type claudeReleaseCache struct {
	sync.Mutex
	version   string
	buildHash string
	expiresAt time.Time
}

type homepageDownloadCacheMeta struct {
	Provider        string    `json:"provider"`
	ID              string    `json:"id"`
	Version         string    `json:"version,omitempty"`
	SourceURL       string    `json:"source_url"`
	FinalURL        string    `json:"final_url,omitempty"`
	FileName        string    `json:"file_name"`
	DisplayName     string    `json:"display_name"`
	ContentType     string    `json:"content_type,omitempty"`
	ETag            string    `json:"etag,omitempty"`
	LastModified    string    `json:"last_modified,omitempty"`
	Size            int64     `json:"size"`
	SHA256          string    `json:"sha256,omitempty"`
	CheckedAt       time.Time `json:"checked_at"`
	DownloadedAt    time.Time `json:"downloaded_at"`
	FailedSourceURL string    `json:"failed_source_url,omitempty"`
	RetryAfter      time.Time `json:"retry_after,omitempty"`
}

type homepageDownloadFlight struct {
	ready     chan struct{}
	readyOnce sync.Once
	done      chan struct{}

	mu            sync.Mutex
	cond          *sync.Cond
	filePath      string
	displayName   string
	contentType   string
	etag          string
	modTime       time.Time
	contentLength int64
	written       int64
	streamable    bool
	finished      bool
	err           error
}

func newHomepageDownloadFlight() *homepageDownloadFlight {
	f := &homepageDownloadFlight{
		ready:         make(chan struct{}),
		done:          make(chan struct{}),
		contentLength: -1,
	}
	f.cond = sync.NewCond(&f.mu)
	return f
}

func (f *homepageDownloadFlight) signalReady() {
	f.readyOnce.Do(func() {
		close(f.ready)
	})
}

func (f *homepageDownloadFlight) finish(err error) {
	f.mu.Lock()
	f.err = err
	f.finished = true
	f.cond.Broadcast()
	f.mu.Unlock()
	f.signalReady()
}

type tailingHomepageDownloadReader struct {
	flight     *homepageDownloadFlight
	file       *os.File
	offset     int64
	ctx        context.Context
	stopCancel func() bool
}

func (r *tailingHomepageDownloadReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for {
		r.flight.mu.Lock()
		for r.offset >= r.flight.written && !r.flight.finished {
			if err := r.ctx.Err(); err != nil {
				r.flight.mu.Unlock()
				return 0, err
			}
			r.flight.cond.Wait()
		}
		avail := r.flight.written - r.offset
		finished := r.flight.finished
		flightErr := r.flight.err
		r.flight.mu.Unlock()

		if avail > 0 {
			toRead := min(int64(len(p)), avail)
			n, err := r.file.ReadAt(p[:toRead], r.offset)
			if n > 0 {
				r.offset += int64(n)
				return n, nil
			}
			if err != nil && !errors.Is(err, io.EOF) {
				return 0, err
			}
			continue
		}
		if finished {
			if flightErr != nil {
				return 0, flightErr
			}
			return 0, io.EOF
		}
	}
}

func (r *tailingHomepageDownloadReader) Close() error {
	if r.stopCancel != nil {
		r.stopCancel()
	}
	return r.file.Close()
}

var (
	latestHomepageDownloads homepageDownloadsCache
	latestClaudeRelease     claudeReleaseCache
	downloadSyncState       = homepageDownloadSyncState{
		lastChecked: make(map[string]time.Time),
		lastSynced:  make(map[string]time.Time),
		lastError:   make(map[string]string),
		syncing:     make(map[string]bool),
	}

	homepageDownloadFlightMu sync.Mutex
	homepageDownloadFlights  = make(map[string]*homepageDownloadFlight)
	homepageDownloadFileSeq  atomic.Uint64
	ponyofishSyncMu          sync.Mutex

	// Test hooks; production code uses the defaults below.
	homepageDownloadNow       = time.Now
	homepageDownloadTransport http.RoundTripper
	homepageDownloadResolver  func(ctx context.Context, provider, id string) (sourceURL string, versioned bool, err error)
	homepageDownloadHostCheck = allowedHomepageDownloadHost
)

// The download page also lists Antigravity IDE under edgedl.me.gvt1.com; the
// homepage offers the Antigravity desktop app, which lives in the
// antigravity-hub bucket.
var antigravityDownloadPattern = regexp.MustCompile(`https://storage\.googleapis\.com/antigravity-public/antigravity-hub/[0-9][^/"'\\\s<>]*/(windows-x64|windows-arm|darwin-arm|darwin-x64|linux-x64|linux-arm)/Antigravity(?:-x64|-arm64)?\.(?:exe|dmg|tar\.gz)`)

func defaultSyncMinutesForProvider(provider string) int {
	if provider == "ponyofish" {
		return defaultPonyofishSyncMinutes
	}
	return defaultClientSyncMinutes
}

func normalizeSyncMinutes(provider string, value int, present bool) int {
	if !present || value < 0 {
		return defaultSyncMinutesForProvider(provider)
	}
	if value == 0 {
		return 0
	}
	return min(max(value, minHomepageDownloadSyncMinutes), maxHomepageDownloadSyncMinutes)
}

func homepageDownloadsSettings() (enabled bool, downloadMode string, syncMinutes map[string]int) {
	common.OptionMapRWMutex.RLock()
	raw := common.OptionMap["HomePageStyleConfig"]
	common.OptionMapRWMutex.RUnlock()

	var cfg homepageStyleOption
	if err := common.UnmarshalJsonStr(raw, &cfg); err != nil {
		return false, "proxy", defaultHomepageSyncMinutesMap()
	}
	enabled = cfg.Style == "simple"
	downloadMode = "proxy"
	if cfg.DownloadMode == "direct" {
		downloadMode = "direct"
	}
	syncMinutes = make(map[string]int, len(homepageDownloadProviders))
	for _, provider := range homepageDownloadProviders {
		val, ok := cfg.DownloadSyncMinutes[provider]
		syncMinutes[provider] = normalizeSyncMinutes(provider, val, ok)
	}
	return enabled, downloadMode, syncMinutes
}

func defaultHomepageSyncMinutesMap() map[string]int {
	res := make(map[string]int, len(homepageDownloadProviders))
	for _, provider := range homepageDownloadProviders {
		res[provider] = defaultSyncMinutesForProvider(provider)
	}
	return res
}

func providerCacheTTL(provider string) time.Duration {
	_, _, syncMinutes := homepageDownloadsSettings()
	minutes := syncMinutes[provider]
	if minutes <= 0 {
		return homepageDownloadsCacheTTL
	}
	return time.Duration(minutes) * time.Minute
}

// GetHomepageDownloads returns the publisher URLs. The frontend picks the
// proxy or direct link from the current download mode, so a cached response
// never carries links for a mode the administrator has since switched away from.
func GetHomepageDownloads(ctx context.Context) HomepageDownloads {
	return getLatestHomepageDownloads(ctx)
}

func getLatestHomepageDownloads(ctx context.Context) HomepageDownloads {
	latestHomepageDownloads.Lock()
	defer latestHomepageDownloads.Unlock()

	now := homepageDownloadNow()
	client := &http.Client{Timeout: 8 * time.Second}

	if !now.Before(latestHomepageDownloads.ponyofishExpiresAt) {
		if rel, err := fetchPonyofishRelease(ctx, client); err == nil {
			latestHomepageDownloads.ponyofish = rel
			latestHomepageDownloads.ponyofishPackages = []HomepageDownload{
				{ID: "windows-x64", Label: "Windows x64", URL: rel.ExeURL},
			}
			latestHomepageDownloads.ponyofishExpiresAt = now.Add(providerCacheTTL("ponyofish"))
		} else {
			if len(latestHomepageDownloads.ponyofishPackages) == 0 {
				if meta, _, ok := loadValidHomepageDownloadCache(homepageDownloadCacheDir(), "ponyofish", "windows-x64"); ok {
					latestHomepageDownloads.ponyofishPackages = []HomepageDownload{
						{ID: "windows-x64", Label: "Windows x64", URL: meta.SourceURL},
					}
					if latestHomepageDownloads.ponyofish == nil && meta.Version != "" {
						latestHomepageDownloads.ponyofish = &ponyofishRelease{
							Version:     meta.Version,
							ExeURL:      meta.SourceURL,
							ExeFilename: meta.DisplayName,
						}
					}
				}
			}
			latestHomepageDownloads.ponyofishExpiresAt = now.Add(homepageDownloadsRetryTTL)
		}
	}

	if !now.Before(latestHomepageDownloads.antigravityExpAt) {
		if packages, err := fetchAntigravityDownloads(ctx, client); err == nil {
			latestHomepageDownloads.antigravity = packages
			latestHomepageDownloads.antigravityExpAt = now.Add(providerCacheTTL("antigravity"))
		} else {
			latestHomepageDownloads.antigravityExpAt = now.Add(homepageDownloadsRetryTTL)
		}
	}

	version := ""
	if latestHomepageDownloads.ponyofish != nil {
		version = latestHomepageDownloads.ponyofish.Version
	}
	return HomepageDownloads{
		Ponyofish:        append([]HomepageDownload(nil), latestHomepageDownloads.ponyofishPackages...),
		PonyofishVersion: version,
		Antigravity:      append([]HomepageDownload(nil), latestHomepageDownloads.antigravity...),
	}
}

func refreshProviderMetadata(ctx context.Context, provider string) error {
	now := homepageDownloadNow()
	client := &http.Client{Timeout: 12 * time.Second}
	switch provider {
	case "ponyofish":
		rel, err := fetchPonyofishRelease(ctx, client)
		if err != nil {
			return err
		}
		latestHomepageDownloads.Lock()
		latestHomepageDownloads.ponyofish = rel
		latestHomepageDownloads.ponyofishPackages = []HomepageDownload{
			{ID: "windows-x64", Label: "Windows x64", URL: rel.ExeURL},
		}
		latestHomepageDownloads.ponyofishExpiresAt = now.Add(providerCacheTTL("ponyofish"))
		latestHomepageDownloads.Unlock()
		return nil
	case "antigravity":
		packages, err := fetchAntigravityDownloads(ctx, client)
		if err != nil {
			return err
		}
		latestHomepageDownloads.Lock()
		latestHomepageDownloads.antigravity = packages
		latestHomepageDownloads.antigravityExpAt = now.Add(providerCacheTTL("antigravity"))
		latestHomepageDownloads.Unlock()
		return nil
	case "claude":
		version, buildHash, err := fetchClaudeReleaseBuild(ctx)
		if err != nil {
			return err
		}
		latestClaudeRelease.Lock()
		latestClaudeRelease.version = version
		latestClaudeRelease.buildHash = buildHash
		latestClaudeRelease.expiresAt = now.Add(providerCacheTTL("claude"))
		latestClaudeRelease.Unlock()
		return nil
	case "codex":
		return nil
	default:
		return ErrHomepageDownloadNotFound
	}
}

// HomepageDownloadsEnabled reports whether the homepage uses the simple style,
// the only style whose pages list and proxy client downloads. Other styles keep
// the download endpoints closed so nobody can spend server traffic through them.
func HomepageDownloadsEnabled() bool {
	enabled, _, _ := homepageDownloadsSettings()
	return enabled
}

func homepageDownloadCacheDir() string {
	if envDir := strings.TrimSpace(os.Getenv("HOMEPAGE_DOWNLOAD_CACHE_DIR")); envDir != "" {
		return envDir
	}
	if diskCachePath := strings.TrimSpace(common.GetDiskCachePath()); diskCachePath != "" {
		return filepath.Join(diskCachePath, "homepage-downloads")
	}
	if absDir, err := filepath.Abs("homepage-downloads"); err == nil {
		return absDir
	}
	return "homepage-downloads"
}

func isSafeHomepageDownloadKeyPart(value string) bool {
	if value == "" {
		return false
	}
	for i := range len(value) {
		ch := value[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_' {
			continue
		}
		return false
	}
	return true
}

func homepageDownloadMetaPath(cacheDir, provider, id string) string {
	return filepath.Join(cacheDir, provider+"__"+id+".meta.json")
}

func loadValidHomepageDownloadCache(cacheDir, provider, id string) (*homepageDownloadCacheMeta, string, bool) {
	metaBytes, err := os.ReadFile(homepageDownloadMetaPath(cacheDir, provider, id))
	if err != nil {
		return nil, "", false
	}
	var meta homepageDownloadCacheMeta
	if err := common.Unmarshal(metaBytes, &meta); err != nil {
		return nil, "", false
	}
	if meta.FileName == "" || filepath.Base(meta.FileName) != meta.FileName || meta.Size <= 0 {
		return nil, "", false
	}
	filePath := filepath.Join(cacheDir, meta.FileName)
	info, err := os.Stat(filePath)
	if err != nil || info.IsDir() || info.Size() != meta.Size {
		return nil, "", false
	}
	return &meta, filePath, true
}

func writeHomepageDownloadMeta(cacheDir, provider, id string, meta *homepageDownloadCacheMeta) error {
	data, err := common.Marshal(meta)
	if err != nil {
		return err
	}
	metaPath := homepageDownloadMetaPath(cacheDir, provider, id)
	tmpPath := fmt.Sprintf("%s.%d.tmp", metaPath, homepageDownloadNow().UnixNano())
	if err := os.WriteFile(tmpPath, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, metaPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func isHomepageDownloadCacheFresh(meta *homepageDownloadCacheMeta, sourceURL string, versioned bool, now time.Time) bool {
	if meta == nil {
		return false
	}
	if !meta.RetryAfter.IsZero() && now.Before(meta.RetryAfter) && (meta.FailedSourceURL == "" || meta.FailedSourceURL == sourceURL) {
		return true
	}
	if meta.SourceURL != sourceURL {
		return false
	}
	if versioned {
		return true
	}
	return now.Before(meta.CheckedAt.Add(providerCacheTTL(meta.Provider)))
}

func openHomepageDownloadFileFromMeta(meta *homepageDownloadCacheMeta, filePath string) (*HomepageDownloadFile, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	filename := meta.DisplayName
	if filename == "" {
		filename = meta.Provider + "-" + meta.ID
	}
	contentType := meta.ContentType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	modTime := meta.DownloadedAt
	if meta.LastModified != "" {
		if parsed, parseErr := http.ParseTime(meta.LastModified); parseErr == nil {
			modTime = parsed
		}
	}
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": filename})
	if meta.Provider == "ponyofish" && meta.ID == "manifest" {
		disposition = ""
		contentType = "application/json; charset=utf-8"
	}
	return &HomepageDownloadFile{
		File:               file,
		Filename:           filename,
		ContentDisposition: disposition,
		ContentType:        contentType,
		ETag:               meta.ETag,
		ModTime:            modTime,
	}, nil
}

var helperSetupExePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*-Setup-([0-9]+(?:\.[0-9]+)*)\.exe$`)

// OpenCachedHelperFile serves /helper/<filename> from the local ponyofish cache.
// Supported filenames:
//   - "manifest.json": raw signed manifest bytes (inline JSON)
//   - "latest.exe": latest cached BrandHelper installer
//   - "BrandHelper-Setup-<version>.exe": installer matching the requested version
func OpenCachedHelperFile(ctx context.Context, filename string) (*HomepageDownloadFile, error) {
	switch {
	case filename == "manifest.json":
		return OpenCachedHomepageDownload(ctx, "ponyofish", "manifest")
	case filename == "latest.exe":
		return OpenCachedHomepageDownload(ctx, "ponyofish", "windows-x64")
	case helperSetupExePattern.MatchString(filename):
		pkg, err := OpenCachedHomepageDownload(ctx, "ponyofish", "windows-x64")
		if err != nil {
			return nil, err
		}
		if pkg.Filename == filename {
			return pkg, nil
		}
		_ = pkg.Close()
		// Try refreshing once in case a newer release was just published.
		if syncErr := syncPonyofishBundle(ctx, homepageDownloadCacheDir(), true); syncErr == nil {
			if meta, filePath, ok := loadValidHomepageDownloadCache(homepageDownloadCacheDir(), "ponyofish", "windows-x64"); ok && meta.DisplayName == filename {
				return openHomepageDownloadFileFromMeta(meta, filePath)
			}
		}
		return nil, ErrHomepageDownloadNotFound
	default:
		return nil, ErrHomepageDownloadNotFound
	}
}

// OpenCachedHomepageDownload serves the requested installer from the local disk
// cache, downloading from the official publisher only when the package is not
// cached yet or when an upstream update is confirmed.
func OpenCachedHomepageDownload(ctx context.Context, provider, id string) (*HomepageDownloadFile, error) {
	if !isSafeHomepageDownloadKeyPart(provider) || !isSafeHomepageDownloadKeyPart(id) {
		return nil, ErrHomepageDownloadNotFound
	}
	cacheDir := homepageDownloadCacheDir()
	if provider == "ponyofish" && homepageDownloadResolver == nil {
		if id != "windows-x64" && id != "manifest" {
			return nil, ErrHomepageDownloadNotFound
		}
		return openCachedPonyofishFile(ctx, cacheDir, id)
	}
	sourceURL, versioned, err := resolveHomepageDownloadSource(ctx, provider, id)
	if err != nil {
		// If upstream metadata lookup fails after a restart, still serve an
		// already-cached installer from disk instead of failing with 404.
		if meta, filePath, ok := loadValidHomepageDownloadCache(cacheDir, provider, id); ok {
			if pkg, openErr := openHomepageDownloadFileFromMeta(meta, filePath); openErr == nil {
				return pkg, nil
			}
		}
		return nil, err
	}
	parsedURL, err := url.Parse(sourceURL)
	if err != nil || parsedURL.Scheme != "https" || !homepageDownloadHostCheck(provider, parsedURL.Hostname()) {
		return nil, fmt.Errorf("unsupported homepage download source")
	}

	now := homepageDownloadNow()
	if meta, filePath, ok := loadValidHomepageDownloadCache(cacheDir, provider, id); ok {
		if !isHomepageDownloadCacheFresh(meta, sourceURL, versioned, now) {
			// Refresh in the background so users never block or time out while
			// a large new installer is still downloading.
			startHomepageDownloadRefresh(cacheDir, provider, id, sourceURL, versioned)
		}
		if pkg, openErr := openHomepageDownloadFileFromMeta(meta, filePath); openErr == nil {
			return pkg, nil
		}
	}

	flight := startHomepageDownloadRefresh(cacheDir, provider, id, sourceURL, versioned)
	select {
	case <-flight.ready:
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	if pkg, err, handled := openHomepageDownloadStreamFromFlight(ctx, flight); handled {
		return pkg, err
	}

	select {
	case <-flight.done:
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	flight.mu.Lock()
	flightErr := flight.err
	flight.mu.Unlock()
	if flightErr != nil {
		return nil, flightErr
	}

	meta, filePath, ok := loadValidHomepageDownloadCache(cacheDir, provider, id)
	if !ok {
		return nil, fmt.Errorf("cached homepage download is unavailable")
	}
	return openHomepageDownloadFileFromMeta(meta, filePath)
}

func openHomepageDownloadStreamFromFlight(ctx context.Context, flight *homepageDownloadFlight) (*HomepageDownloadFile, error, bool) {
	flight.mu.Lock()
	streamable := flight.streamable
	finished := flight.finished
	flightErr := flight.err
	filePath := flight.filePath
	filename := flight.displayName
	contentType := flight.contentType
	etag := flight.etag
	modTime := flight.modTime
	contentLength := flight.contentLength
	flight.mu.Unlock()

	if !streamable {
		if finished && flightErr != nil {
			return nil, flightErr, true
		}
		return nil, nil, false
	}
	if finished {
		if flightErr != nil {
			return nil, flightErr, true
		}
		return nil, nil, false
	}

	file, err := os.Open(filePath)
	if err != nil {
		return nil, nil, false
	}
	stopCancel := context.AfterFunc(ctx, func() {
		flight.mu.Lock()
		flight.cond.Broadcast()
		flight.mu.Unlock()
	})
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	reader := &tailingHomepageDownloadReader{
		flight:     flight,
		file:       file,
		ctx:        ctx,
		stopCancel: stopCancel,
	}
	return &HomepageDownloadFile{
		Stream:             reader,
		ContentLength:      contentLength,
		Filename:           filename,
		ContentDisposition: mime.FormatMediaType("attachment", map[string]string{"filename": filename}),
		ContentType:        contentType,
		ETag:               etag,
		ModTime:            modTime,
	}, nil, true
}

func startHomepageDownloadRefresh(cacheDir, provider, id, sourceURL string, versioned bool) *homepageDownloadFlight {
	key := provider + ":" + id

	homepageDownloadFlightMu.Lock()
	flight, exists := homepageDownloadFlights[key]
	if !exists {
		flight = newHomepageDownloadFlight()
		homepageDownloadFlights[key] = flight
		go func() {
			err := refreshHomepageDownloadCache(flight, cacheDir, provider, id, sourceURL, versioned)
			flight.finish(err)
			homepageDownloadFlightMu.Lock()
			delete(homepageDownloadFlights, key)
			close(flight.done)
			homepageDownloadFlightMu.Unlock()
		}()
	}
	homepageDownloadFlightMu.Unlock()
	return flight
}

func newHomepageDownloadHTTPClient(provider string) *http.Client {
	transport := homepageDownloadTransport
	if transport == nil {
		cloned := http.DefaultTransport.(*http.Transport).Clone()
		cloned.ResponseHeaderTimeout = 30 * time.Second
		transport = cloned
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if len(via) >= 10 || request.URL.Scheme != "https" || !homepageDownloadHostCheck(provider, request.URL.Hostname()) {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

func refreshHomepageDownloadCache(flight *homepageDownloadFlight, cacheDir, provider, id, sourceURL string, versioned bool) error {
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return err
	}

	now := homepageDownloadNow()
	existingMeta, _, hasExisting := loadValidHomepageDownloadCache(cacheDir, provider, id)
	if hasExisting && isHomepageDownloadCacheFresh(existingMeta, sourceURL, versioned, now) {
		return nil
	}

	client := newHomepageDownloadHTTPClient(provider)
	ctx, cancel := context.WithTimeout(context.Background(), homepageDownloadTransferTimeout)
	defer cancel()

	// For fixed (unversioned) official URLs that already have a cached copy,
	// probe with HEAD first so we only pull the installer when the upstream
	// package has actually changed.
	sendConditionalGet := false
	if hasExisting && !versioned && existingMeta.SourceURL == sourceURL {
		unchanged, needGet, headErr := checkHomepageDownloadHead(ctx, client, sourceURL, existingMeta)
		if headErr != nil {
			deferHomepageDownloadRetry(cacheDir, provider, id, sourceURL, existingMeta, now, headErr)
			return nil
		}
		if unchanged {
			existingMeta.CheckedAt = now
			existingMeta.FailedSourceURL = ""
			existingMeta.RetryAfter = time.Time{}
			_ = writeHomepageDownloadMeta(cacheDir, provider, id, existingMeta)
			return nil
		}
		sendConditionalGet = needGet
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, sourceURL, nil)
	if err != nil {
		return err
	}
	request.Header.Set("User-Agent", "new-api-homepage-downloads")
	if sendConditionalGet && hasExisting {
		if existingMeta.ETag != "" {
			request.Header.Set("If-None-Match", existingMeta.ETag)
		}
		if existingMeta.LastModified != "" {
			request.Header.Set("If-Modified-Since", existingMeta.LastModified)
		}
	}

	response, err := client.Do(request)
	if err != nil {
		if hasExisting {
			deferHomepageDownloadRetry(cacheDir, provider, id, sourceURL, existingMeta, now, err)
			return nil
		}
		return err
	}
	defer response.Body.Close()

	if response.StatusCode == http.StatusNotModified && hasExisting {
		existingMeta.CheckedAt = now
		existingMeta.FailedSourceURL = ""
		existingMeta.RetryAfter = time.Time{}
		_ = writeHomepageDownloadMeta(cacheDir, provider, id, existingMeta)
		return nil
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		statusErr := fmt.Errorf("homepage download source returned %d", response.StatusCode)
		if hasExisting {
			deferHomepageDownloadRetry(cacheDir, provider, id, sourceURL, existingMeta, now, statusErr)
			return nil
		}
		return statusErr
	}

	fileName := fmt.Sprintf("%s__%s__%d_%d.pkg", provider, id, now.UnixNano(), homepageDownloadFileSeq.Add(1))
	finalPath := filepath.Join(cacheDir, fileName)
	dstFile, err := os.OpenFile(finalPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}

	displayName := extractHomepageDownloadFilename(response, provider, id)
	contentType := response.Header.Get("Content-Type")
	etag := response.Header.Get("ETag")
	lastModified := response.Header.Get("Last-Modified")
	modTime := now
	if lastModified != "" {
		if parsed, parseErr := http.ParseTime(lastModified); parseErr == nil {
			modTime = parsed
		}
	}

	// Publish the in-progress file to any cold-start callers so they can stream
	// bytes immediately while the cache file is being written.
	flight.mu.Lock()
	flight.filePath = finalPath
	flight.displayName = displayName
	flight.contentType = contentType
	flight.etag = etag
	flight.modTime = modTime
	flight.contentLength = response.ContentLength
	flight.streamable = true
	flight.mu.Unlock()
	flight.signalReady()

	var written int64
	var copyErr error
	buf := make([]byte, 64*1024)
	for {
		nr, readErr := response.Body.Read(buf)
		if nr > 0 {
			nw, writeErr := dstFile.Write(buf[:nr])
			if nw > 0 {
				written += int64(nw)
				flight.mu.Lock()
				flight.written = written
				flight.cond.Broadcast()
				flight.mu.Unlock()
			}
			if writeErr != nil {
				copyErr = writeErr
				break
			}
			if nw != nr {
				copyErr = io.ErrShortWrite
				break
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				copyErr = readErr
			}
			break
		}
	}

	closeErr := dstFile.Close()
	if copyErr != nil || closeErr != nil || written <= 0 || (response.ContentLength >= 0 && written != response.ContentLength) {
		_ = os.Remove(finalPath)
		downloadErr := copyErr
		if downloadErr == nil {
			downloadErr = closeErr
		}
		if downloadErr == nil {
			downloadErr = fmt.Errorf("incomplete homepage download: got %d bytes, expected %d", written, response.ContentLength)
		}
		if hasExisting {
			deferHomepageDownloadRetry(cacheDir, provider, id, sourceURL, existingMeta, now, downloadErr)
			return nil
		}
		return downloadErr
	}

	finalURL := sourceURL
	if response.Request != nil && response.Request.URL != nil {
		finalURL = response.Request.URL.String()
	}
	newMeta := &homepageDownloadCacheMeta{
		Provider:     provider,
		ID:           id,
		SourceURL:    sourceURL,
		FinalURL:     finalURL,
		FileName:     fileName,
		DisplayName:  displayName,
		ContentType:  contentType,
		ETag:         etag,
		LastModified: lastModified,
		Size:         written,
		CheckedAt:    now,
		DownloadedAt: now,
	}
	if err := writeHomepageDownloadMeta(cacheDir, provider, id, newMeta); err != nil {
		_ = os.Remove(finalPath)
		if hasExisting {
			deferHomepageDownloadRetry(cacheDir, provider, id, sourceURL, existingMeta, now, err)
			return nil
		}
		return err
	}

	cleanupOldHomepageDownloadFiles(cacheDir, provider, id, fileName)
	return nil
}

func checkHomepageDownloadHead(ctx context.Context, client *http.Client, sourceURL string, meta *homepageDownloadCacheMeta) (unchanged bool, needConditionalGet bool, err error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, sourceURL, nil)
	if err != nil {
		return false, false, err
	}
	request.Header.Set("User-Agent", "new-api-homepage-downloads")
	if meta.ETag != "" {
		request.Header.Set("If-None-Match", meta.ETag)
	}
	if meta.LastModified != "" {
		request.Header.Set("If-Modified-Since", meta.LastModified)
	}

	response, err := client.Do(request)
	if err != nil {
		return false, false, err
	}
	defer response.Body.Close()

	if response.StatusCode == http.StatusNotModified {
		return true, false, nil
	}
	if response.StatusCode == http.StatusMethodNotAllowed || response.StatusCode == http.StatusNotImplemented || response.StatusCode == http.StatusForbidden {
		return false, true, nil
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return false, false, fmt.Errorf("homepage download HEAD returned %d", response.StatusCode)
	}

	etag := response.Header.Get("ETag")
	if etag != "" && meta.ETag != "" {
		return strings.TrimPrefix(strings.TrimSpace(etag), "W/") == strings.TrimPrefix(strings.TrimSpace(meta.ETag), "W/"), false, nil
	}
	lastModified := response.Header.Get("Last-Modified")
	if lastModified != "" && meta.LastModified != "" {
		if lastModified != meta.LastModified {
			return false, false, nil
		}
		if response.ContentLength > 0 && response.ContentLength != meta.Size {
			return false, false, nil
		}
		return true, false, nil
	}
	finalURL := sourceURL
	if response.Request != nil && response.Request.URL != nil {
		finalURL = response.Request.URL.String()
	}
	if homepageDownloadURLPathEqual(finalURL, meta.FinalURL) && response.ContentLength > 0 && response.ContentLength == meta.Size {
		return true, false, nil
	}
	return false, true, nil
}

func homepageDownloadURLPathEqual(a, b string) bool {
	if a == b {
		return true
	}
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	if errA != nil || errB != nil {
		return false
	}
	return strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(ua.Host, ub.Host) && ua.Path == ub.Path
}

func deferHomepageDownloadRetry(cacheDir, provider, id, sourceURL string, meta *homepageDownloadCacheMeta, now time.Time, err error) {
	common.SysLog(fmt.Sprintf("homepage download refresh failed for %s/%s; serving cached copy: %v", provider, id, err))
	meta.FailedSourceURL = sourceURL
	meta.RetryAfter = now.Add(homepageDownloadsRetryTTL)
	_ = writeHomepageDownloadMeta(cacheDir, provider, id, meta)
}

func extractHomepageDownloadFilename(response *http.Response, provider, id string) string {
	// Storage hosts such as GitHub release assets serve files under opaque
	// object names, so the publisher's Content-Disposition name wins.
	filename := ""
	if _, params, parseErr := mime.ParseMediaType(response.Header.Get("Content-Disposition")); parseErr == nil {
		filename = path.Base(strings.ReplaceAll(params["filename"], "\\", "/"))
	}
	if filename == "" || filename == "." || filename == "/" {
		if response.Request != nil && response.Request.URL != nil {
			filename = path.Base(response.Request.URL.Path)
			if decoded, decodeErr := url.PathUnescape(filename); decodeErr == nil {
				filename = decoded
			}
		}
	}
	if filename == "" || filename == "." || filename == "/" {
		filename = provider + "-" + id
	}
	return filename
}

func cleanupOldHomepageDownloadFiles(cacheDir, provider, id, activeFileName string) {
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return
	}
	pkgPrefix := provider + "__" + id + "__"
	metaTmpPrefix := provider + "__" + id + ".meta.json."
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if name == activeFileName {
			continue
		}
		if strings.HasPrefix(name, pkgPrefix) && (strings.HasSuffix(name, ".pkg") || strings.HasSuffix(name, ".pkg.tmp")) {
			_ = os.Remove(filepath.Join(cacheDir, name))
		} else if strings.HasPrefix(name, metaTmpPrefix) && strings.HasSuffix(name, ".tmp") {
			_ = os.Remove(filepath.Join(cacheDir, name))
		}
	}
}

func resolveHomepageDownloadSource(ctx context.Context, provider, id string) (string, bool, error) {
	if homepageDownloadResolver != nil {
		return homepageDownloadResolver(ctx, provider, id)
	}
	switch provider {
	case "claude":
		platform, ok := map[string]string{
			"windows-x64":   "win32/x64",
			"windows-arm64": "win32/arm64",
			"macos":         "darwin/universal",
		}[id]
		if !ok {
			break
		}
		// claude.ai sits behind a bot check that rejects many server IPs, so
		// the installer is located through the release feed on downloads.claude.ai.
		if target, err := claudeInstallerURL(ctx, platform); err == nil {
			return target, true, nil
		}
		if platform == "darwin/universal" {
			return "https://claude.ai/api/desktop/darwin/universal/dmg/latest/redirect", false, nil
		}
		return "https://claude.ai/api/desktop/" + platform + "/offline/latest/redirect", false, nil
	case "codex":
		if target, ok := map[string]string{
			"macos-arm64": "https://persistent.oaistatic.com/codex-app-prod/Codex.dmg",
			"windows-x64": "https://get.microsoft.com/installer/download/9PLM9XGG6VKS",
		}[id]; ok {
			return target, false, nil
		}
	case "ponyofish":
		rel := getLatestPonyofishRelease(ctx)
		if rel != nil {
			switch id {
			case "windows-x64":
				return rel.ExeURL, true, nil
			case "manifest":
				return rel.ManifestURL, true, nil
			}
		}
	case "antigravity":
		downloads := getLatestHomepageDownloads(ctx)
		for _, download := range downloads.Antigravity {
			if download.ID == id {
				return download.URL, true, nil
			}
		}
	}
	return "", false, ErrHomepageDownloadNotFound
}

func homepageDownloadSourceURL(ctx context.Context, provider, id string) (string, error) {
	sourceURL, _, err := resolveHomepageDownloadSource(ctx, provider, id)
	return sourceURL, err
}

func allowedHomepageDownloadHost(provider, hostname string) bool {
	hostname = strings.ToLower(strings.TrimSuffix(hostname, "."))
	allowedHosts := map[string][]string{
		"ponyofish":   {"github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com"},
		"claude":      {"claude.ai", "claude.com", "downloads.claude.ai", "anthropic.com", "anthropic-downloads.s3.amazonaws.com", "claude-desktop-updates.s3.amazonaws.com"},
		"codex":       {"persistent.oaistatic.com", "openai.com", "oaistatic.com", "get.microsoft.com"},
		"antigravity": {"storage.googleapis.com"},
	}
	for _, allowedHost := range allowedHosts[provider] {
		if hostname == allowedHost {
			return true
		}
	}
	return false
}

var claudeReleaseBuildPattern = regexp.MustCompile(`^https://downloads\.claude\.ai/releases/darwin/universal/([0-9][0-9.]*)/Claude-([0-9a-f]{40})\.zip$`)

// claudeInstallerURL builds the installer URL for a platform from the macOS
// release feed; every platform shares the version and build hash it lists.
func claudeInstallerURL(ctx context.Context, platform string) (string, error) {
	version, buildHash, err := getLatestClaudeRelease(ctx)
	if err != nil {
		return "", err
	}
	if platform == "darwin/universal" {
		return "https://downloads.claude.ai/releases/" + platform + "/" + version + "/Claude-" + buildHash + ".dmg", nil
	}
	// The Windows ClaudeSetup exe is an online stub, and the standard MSIX
	// still downloads the Cowork VM and Claude Code on first use. The
	// offline MSIX bundles both, so it installs and runs without reaching
	// Anthropic's download hosts.
	return "https://downloads.claude.ai/releases-offline/" + platform + "/" + version + "/Claude-" + buildHash + "-offline.msix", nil
}

func getLatestClaudeRelease(ctx context.Context) (string, string, error) {
	latestClaudeRelease.Lock()
	defer latestClaudeRelease.Unlock()

	now := homepageDownloadNow()
	if !now.Before(latestClaudeRelease.expiresAt) {
		version, buildHash, err := fetchClaudeReleaseBuild(ctx)
		if err == nil {
			latestClaudeRelease.version = version
			latestClaudeRelease.buildHash = buildHash
			latestClaudeRelease.expiresAt = now.Add(providerCacheTTL("claude"))
		} else {
			latestClaudeRelease.expiresAt = now.Add(homepageDownloadsRetryTTL)
		}
	}
	if latestClaudeRelease.version == "" || latestClaudeRelease.buildHash == "" {
		return "", "", fmt.Errorf("Claude release feed has no usable current release")
	}
	return latestClaudeRelease.version, latestClaudeRelease.buildHash, nil
}

func fetchClaudeReleaseBuild(ctx context.Context) (string, string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://downloads.claude.ai/releases/darwin/universal/RELEASES.json", nil)
	if err != nil {
		return "", "", err
	}
	request.Header.Set("User-Agent", "new-api-homepage-downloads")
	response, err := (&http.Client{Timeout: 8 * time.Second}).Do(request)
	if err != nil {
		return "", "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("Claude release feed returned %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return "", "", err
	}
	var feed struct {
		CurrentRelease string `json:"currentRelease"`
		Releases       []struct {
			Version  string `json:"version"`
			UpdateTo struct {
				URL string `json:"url"`
			} `json:"updateTo"`
		} `json:"releases"`
	}
	if err := common.Unmarshal(body, &feed); err != nil {
		return "", "", err
	}
	for _, release := range feed.Releases {
		if release.Version != feed.CurrentRelease {
			continue
		}
		match := claudeReleaseBuildPattern.FindStringSubmatch(release.UpdateTo.URL)
		if match == nil || match[1] != release.Version {
			break
		}
		return match[1], match[2], nil
	}
	return "", "", fmt.Errorf("Claude release feed has no usable current release")
}

func getLatestPonyofishRelease(ctx context.Context) *ponyofishRelease {
	latestHomepageDownloads.Lock()
	defer latestHomepageDownloads.Unlock()

	now := homepageDownloadNow()
	if !now.Before(latestHomepageDownloads.ponyofishExpiresAt) {
		client := &http.Client{Timeout: 8 * time.Second}
		if rel, err := fetchPonyofishRelease(ctx, client); err == nil {
			latestHomepageDownloads.ponyofish = rel
			latestHomepageDownloads.ponyofishPackages = []HomepageDownload{
				{ID: "windows-x64", Label: "Windows x64", URL: rel.ExeURL},
			}
			latestHomepageDownloads.ponyofishExpiresAt = now.Add(providerCacheTTL("ponyofish"))
		} else {
			latestHomepageDownloads.ponyofishExpiresAt = now.Add(homepageDownloadsRetryTTL)
		}
	}
	if latestHomepageDownloads.ponyofish == nil {
		return nil
	}
	copied := *latestHomepageDownloads.ponyofish
	return &copied
}

func fetchPonyofishRelease(ctx context.Context, client *http.Client) (*ponyofishRelease, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/kalisam2015/ponyofish/releases/latest", nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("User-Agent", "new-api-homepage-downloads")

	response, err := client.Do(request)
	if err == nil {
		defer response.Body.Close()
		if response.StatusCode >= http.StatusOK && response.StatusCode < http.StatusMultipleChoices {
			body, readErr := io.ReadAll(io.LimitReader(response.Body, 2<<20))
			if readErr != nil {
				return nil, readErr
			}
			return parsePonyofishRelease(body)
		}
	}

	// Fallback to releases/latest redirect when anonymous GitHub API rate limit is hit.
	tagRequest, err := http.NewRequestWithContext(ctx, http.MethodHead, "https://github.com/kalisam2015/ponyofish/releases/latest", nil)
	if err != nil {
		return nil, err
	}
	tagRequest.Header.Set("User-Agent", "new-api-homepage-downloads")
	tagClient := *client
	tagClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	tagResponse, err := tagClient.Do(tagRequest)
	if err != nil {
		return nil, err
	}
	tagResponse.Body.Close()
	return ponyofishReleaseForPage(tagResponse.Header.Get("Location"))
}

var ponyofishReleaseTagPattern = regexp.MustCompile(`^https://github\.com/kalisam2015/ponyofish/releases/tag/(v([0-9]+(?:\.[0-9]+)*))$`)

func ponyofishReleaseForPage(location string) (*ponyofishRelease, error) {
	match := ponyofishReleaseTagPattern.FindStringSubmatch(location)
	if match == nil {
		return nil, fmt.Errorf("Ponyofish latest release redirect is not a stable tag")
	}
	tag := match[1]
	version := match[2]
	exeFilename := "PonyoFish-Setup-" + version + ".exe"
	base := "https://github.com/kalisam2015/ponyofish/releases/download/" + tag + "/"
	return &ponyofishRelease{
		Version:     version,
		Tag:         tag,
		ExeURL:      base + exeFilename,
		ExeFilename: exeFilename,
		ManifestURL: base + "manifest.json",
	}, nil
}

func parsePonyofishRelease(body []byte) (*ponyofishRelease, error) {
	var release struct {
		TagName    string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := common.Unmarshal(body, &release); err != nil {
		return nil, err
	}
	if release.Draft || release.Prerelease {
		return nil, fmt.Errorf("Ponyofish latest release is not stable")
	}

	const urlPrefix = "https://github.com/kalisam2015/ponyofish/releases/download/"
	var exeURL, exeFilename, manifestURL, version string
	for _, asset := range release.Assets {
		if !strings.HasPrefix(asset.URL, urlPrefix) {
			continue
		}
		if asset.Name == "manifest.json" {
			manifestURL = asset.URL
			continue
		}
		if m := helperSetupExePattern.FindStringSubmatch(asset.Name); m != nil {
			exeURL = asset.URL
			exeFilename = asset.Name
			version = m[1]
		}
	}
	if exeURL == "" || manifestURL == "" {
		return nil, fmt.Errorf("Ponyofish release is missing required exe or manifest.json asset")
	}
	return &ponyofishRelease{
		Version:     version,
		Tag:         release.TagName,
		ExeURL:      exeURL,
		ExeFilename: exeFilename,
		ManifestURL: manifestURL,
	}, nil
}

type ponyofishManifestHelper struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
}

func parsePonyofishManifestHelper(raw []byte) (*ponyofishManifestHelper, error) {
	var envelope struct {
		Payload string `json:"payload"`
		Sig     string `json:"sig"`
	}
	if err := common.Unmarshal(raw, &envelope); err != nil {
		return nil, fmt.Errorf("invalid ponyofish manifest envelope: %w", err)
	}
	if envelope.Payload == "" || envelope.Sig == "" {
		return nil, fmt.Errorf("ponyofish manifest missing payload or signature")
	}
	decoded, err := base64.StdEncoding.DecodeString(envelope.Payload)
	if err != nil {
		return nil, fmt.Errorf("invalid ponyofish manifest payload base64: %w", err)
	}
	var payload struct {
		Helper ponyofishManifestHelper `json:"helper"`
	}
	if err := common.Unmarshal(decoded, &payload); err != nil {
		return nil, fmt.Errorf("invalid ponyofish manifest payload json: %w", err)
	}
	if payload.Helper.Version == "" || payload.Helper.Size <= 0 || len(payload.Helper.SHA256) != 64 {
		return nil, fmt.Errorf("ponyofish manifest helper metadata incomplete")
	}
	return &payload.Helper, nil
}

func openCachedPonyofishFile(ctx context.Context, cacheDir, id string) (*HomepageDownloadFile, error) {
	now := homepageDownloadNow()
	rel := getLatestPonyofishRelease(ctx)
	exeMeta, exePath, hasExe := loadValidHomepageDownloadCache(cacheDir, "ponyofish", "windows-x64")
	manifestMeta, manifestPath, hasManifest := loadValidHomepageDownloadCache(cacheDir, "ponyofish", "manifest")
	hasBoth := hasExe && hasManifest && exeMeta.Version != "" && exeMeta.Version == manifestMeta.Version

	if hasBoth {
		if rel != nil && exeMeta.SourceURL != rel.ExeURL {
			if exeMeta.RetryAfter.IsZero() || !now.Before(exeMeta.RetryAfter) || exeMeta.FailedSourceURL != rel.ExeURL {
				go func() {
					_ = syncPonyofishBundle(context.Background(), cacheDir, false)
				}()
			}
		}
		if id == "manifest" {
			return openHomepageDownloadFileFromMeta(manifestMeta, manifestPath)
		}
		return openHomepageDownloadFileFromMeta(exeMeta, exePath)
	}

	if err := syncPonyofishBundle(ctx, cacheDir, false); err != nil {
		// Fall back to whatever valid file exists on disk if upstream failed.
		if id == "manifest" && hasManifest {
			return openHomepageDownloadFileFromMeta(manifestMeta, manifestPath)
		}
		if id == "windows-x64" && hasExe {
			return openHomepageDownloadFileFromMeta(exeMeta, exePath)
		}
		return nil, err
	}

	meta, filePath, ok := loadValidHomepageDownloadCache(cacheDir, "ponyofish", id)
	if !ok {
		return nil, fmt.Errorf("cached ponyofish file %s unavailable", id)
	}
	return openHomepageDownloadFileFromMeta(meta, filePath)
}

// syncPonyofishBundle downloads manifest.json and BrandHelper-Setup-<ver>.exe
// together, verifies the exe size and SHA256 against manifest.json, and
// commits both files atomically while preserving raw manifest.json bytes.
func syncPonyofishBundle(ctx context.Context, cacheDir string, forceRefreshMeta bool) error {
	ponyofishSyncMu.Lock()
	defer ponyofishSyncMu.Unlock()

	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return err
	}

	if forceRefreshMeta {
		if err := refreshProviderMetadata(ctx, "ponyofish"); err != nil {
			return err
		}
	}
	rel := getLatestPonyofishRelease(ctx)
	if rel == nil {
		return fmt.Errorf("ponyofish latest release is unavailable")
	}

	now := homepageDownloadNow()
	exeMeta, _, hasExe := loadValidHomepageDownloadCache(cacheDir, "ponyofish", "windows-x64")
	manifestMeta, _, hasManifest := loadValidHomepageDownloadCache(cacheDir, "ponyofish", "manifest")
	if hasExe && hasManifest && exeMeta.SourceURL == rel.ExeURL && manifestMeta.SourceURL == rel.ManifestURL {
		return nil
	}

	for _, rawURL := range []string{rel.ManifestURL, rel.ExeURL} {
		parsed, err := url.Parse(rawURL)
		if err != nil || parsed.Scheme != "https" || !homepageDownloadHostCheck("ponyofish", parsed.Hostname()) {
			return fmt.Errorf("unsupported ponyofish download source")
		}
	}

	client := newHomepageDownloadHTTPClient("ponyofish")
	dlCtx, cancel := context.WithTimeout(ctx, homepageDownloadTransferTimeout)
	defer cancel()

	// 1. Download raw manifest.json bytes.
	manifestReq, err := http.NewRequestWithContext(dlCtx, http.MethodGet, rel.ManifestURL, nil)
	if err != nil {
		return err
	}
	manifestReq.Header.Set("User-Agent", "new-api-homepage-downloads")
	manifestResp, err := client.Do(manifestReq)
	if err != nil {
		if hasExe {
			deferHomepageDownloadRetry(cacheDir, "ponyofish", "windows-x64", rel.ExeURL, exeMeta, now, err)
		}
		return err
	}
	manifestBytes, readErr := io.ReadAll(io.LimitReader(manifestResp.Body, 4<<20))
	manifestResp.Body.Close()
	if readErr != nil {
		return readErr
	}
	if manifestResp.StatusCode < http.StatusOK || manifestResp.StatusCode >= http.StatusMultipleChoices {
		statusErr := fmt.Errorf("ponyofish manifest download returned %d", manifestResp.StatusCode)
		if hasExe {
			deferHomepageDownloadRetry(cacheDir, "ponyofish", "windows-x64", rel.ExeURL, exeMeta, now, statusErr)
		}
		return statusErr
	}

	helperInfo, err := parsePonyofishManifestHelper(manifestBytes)
	if err != nil {
		return err
	}

	// 2. Download exe and verify size + SHA256 against manifest.json.
	exeReq, err := http.NewRequestWithContext(dlCtx, http.MethodGet, rel.ExeURL, nil)
	if err != nil {
		return err
	}
	exeReq.Header.Set("User-Agent", "new-api-homepage-downloads")
	exeResp, err := client.Do(exeReq)
	if err != nil {
		if hasExe {
			deferHomepageDownloadRetry(cacheDir, "ponyofish", "windows-x64", rel.ExeURL, exeMeta, now, err)
		}
		return err
	}
	defer exeResp.Body.Close()
	if exeResp.StatusCode < http.StatusOK || exeResp.StatusCode >= http.StatusMultipleChoices {
		statusErr := fmt.Errorf("ponyofish exe download returned %d", exeResp.StatusCode)
		if hasExe {
			deferHomepageDownloadRetry(cacheDir, "ponyofish", "windows-x64", rel.ExeURL, exeMeta, now, statusErr)
		}
		return statusErr
	}

	exeFileName := fmt.Sprintf("ponyofish__windows-x64__%d_%d.pkg", now.UnixNano(), homepageDownloadFileSeq.Add(1))
	exeFinalPath := filepath.Join(cacheDir, exeFileName)
	exeFile, err := os.OpenFile(exeFinalPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}

	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(exeFile, hasher), exeResp.Body)
	closeErr := exeFile.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(exeFinalPath)
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}

	actualSHA := hex.EncodeToString(hasher.Sum(nil))
	if written != helperInfo.Size || !strings.EqualFold(actualSHA, helperInfo.SHA256) {
		_ = os.Remove(exeFinalPath)
		verifyErr := fmt.Errorf("ponyofish exe integrity mismatch: size=%d (want %d), sha256=%s (want %s)", written, helperInfo.Size, actualSHA, helperInfo.SHA256)
		if hasExe {
			deferHomepageDownloadRetry(cacheDir, "ponyofish", "windows-x64", rel.ExeURL, exeMeta, now, verifyErr)
		}
		return verifyErr
	}

	// 3. Persist raw manifest.json bytes verbatim.
	manifestFileName := fmt.Sprintf("ponyofish__manifest__%d_%d.pkg", now.UnixNano(), homepageDownloadFileSeq.Add(1))
	manifestFinalPath := filepath.Join(cacheDir, manifestFileName)
	if err := os.WriteFile(manifestFinalPath, manifestBytes, 0o600); err != nil {
		_ = os.Remove(exeFinalPath)
		return err
	}

	displayExeName := rel.ExeFilename
	if displayExeName == "" {
		displayExeName = "PonyoFish-Setup-" + helperInfo.Version + ".exe"
	}
	newExeMeta := &homepageDownloadCacheMeta{
		Provider:     "ponyofish",
		ID:           "windows-x64",
		Version:      helperInfo.Version,
		SourceURL:    rel.ExeURL,
		FinalURL:     rel.ExeURL,
		FileName:     exeFileName,
		DisplayName:  displayExeName,
		ContentType:  "application/octet-stream",
		ETag:         exeResp.Header.Get("ETag"),
		LastModified: exeResp.Header.Get("Last-Modified"),
		Size:         written,
		SHA256:       actualSHA,
		CheckedAt:    now,
		DownloadedAt: now,
	}
	newManifestMeta := &homepageDownloadCacheMeta{
		Provider:     "ponyofish",
		ID:           "manifest",
		Version:      helperInfo.Version,
		SourceURL:    rel.ManifestURL,
		FinalURL:     rel.ManifestURL,
		FileName:     manifestFileName,
		DisplayName:  "manifest.json",
		ContentType:  "application/json; charset=utf-8",
		ETag:         manifestResp.Header.Get("ETag"),
		LastModified: manifestResp.Header.Get("Last-Modified"),
		Size:         int64(len(manifestBytes)),
		CheckedAt:    now,
		DownloadedAt: now,
	}

	// Commit exe meta first, then manifest meta so clients seeing the new manifest
	// always find the matching exe already available.
	if err := writeHomepageDownloadMeta(cacheDir, "ponyofish", "windows-x64", newExeMeta); err != nil {
		_ = os.Remove(exeFinalPath)
		_ = os.Remove(manifestFinalPath)
		return err
	}
	if err := writeHomepageDownloadMeta(cacheDir, "ponyofish", "manifest", newManifestMeta); err != nil {
		_ = os.Remove(manifestFinalPath)
		return err
	}

	cleanupOldHomepageDownloadFiles(cacheDir, "ponyofish", "windows-x64", exeFileName)
	cleanupOldHomepageDownloadFiles(cacheDir, "ponyofish", "manifest", manifestFileName)
	return nil
}

// StartHomepageDownloadSyncTask starts the background scheduler that checks and
// pre-downloads configured client packages when the simple homepage is enabled.
// When the default homepage style is active, no checks or downloads occur.
func StartHomepageDownloadSyncTask() {
	downloadSyncState.Lock()
	if downloadSyncState.started {
		downloadSyncState.Unlock()
		return
	}
	downloadSyncState.started = true
	downloadSyncState.Unlock()

	go func() {
		// Short initial delay so options are loaded before the first tick.
		select {
		case <-time.After(15 * time.Second):
			runHomepageDownloadSyncTick(context.Background())
		}

		ticker := time.NewTicker(1 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			runHomepageDownloadSyncTick(context.Background())
		}
	}()
}

func runHomepageDownloadSyncTick(ctx context.Context) {
	enabled, downloadMode, syncMinutes := homepageDownloadsSettings()
	if !enabled {
		return
	}
	prefetchFiles := downloadMode == "proxy"
	now := homepageDownloadNow()

	for _, provider := range homepageDownloadProviders {
		interval := syncMinutes[provider]
		if interval <= 0 {
			continue
		}
		downloadSyncState.Lock()
		isSyncing := downloadSyncState.syncing[provider]
		lastChecked := downloadSyncState.lastChecked[provider]
		due := !isSyncing && (lastChecked.IsZero() || !now.Before(lastChecked.Add(time.Duration(interval)*time.Minute)))
		if due {
			downloadSyncState.syncing[provider] = true
		}
		downloadSyncState.Unlock()

		if !due {
			continue
		}
		go func(p string, prefetch bool) {
			runSingleProviderSync(ctx, p, prefetch)
		}(provider, prefetchFiles)
	}
}

func runSingleProviderSync(ctx context.Context, provider string, prefetchFiles bool) {
	defer func() {
		downloadSyncState.Lock()
		downloadSyncState.syncing[provider] = false
		downloadSyncState.Unlock()
	}()

	// Re-check gate in case admin switched back to default style.
	if !HomepageDownloadsEnabled() {
		return
	}

	now := homepageDownloadNow()
	err := syncHomepageDownloadProvider(ctx, provider, prefetchFiles)

	downloadSyncState.Lock()
	downloadSyncState.lastChecked[provider] = now
	if err != nil {
		downloadSyncState.lastError[provider] = err.Error()
	} else {
		downloadSyncState.lastError[provider] = ""
		downloadSyncState.lastSynced[provider] = homepageDownloadNow()
	}
	downloadSyncState.Unlock()
}

func syncHomepageDownloadProvider(ctx context.Context, provider string, prefetchFiles bool) error {
	cacheDir := homepageDownloadCacheDir()
	if err := refreshProviderMetadata(ctx, provider); err != nil {
		return err
	}
	if !prefetchFiles {
		return nil
	}

	if provider == "ponyofish" {
		return syncPonyofishBundle(ctx, cacheDir, false)
	}

	ids := providerPackageIDs(ctx, provider)
	var firstErr error
	for _, id := range ids {
		if !HomepageDownloadsEnabled() {
			return nil
		}
		sourceURL, versioned, err := resolveHomepageDownloadSource(ctx, provider, id)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		parsedURL, err := url.Parse(sourceURL)
		if err != nil || parsedURL.Scheme != "https" || !homepageDownloadHostCheck(provider, parsedURL.Hostname()) {
			continue
		}
		flight := startHomepageDownloadRefresh(cacheDir, provider, id, sourceURL, versioned)
		select {
		case <-flight.done:
			flight.mu.Lock()
			fErr := flight.err
			flight.mu.Unlock()
			if fErr != nil && firstErr == nil {
				firstErr = fErr
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return firstErr
}

func providerPackageIDs(ctx context.Context, provider string) []string {
	switch provider {
	case "ponyofish":
		return []string{"windows-x64", "manifest"}
	case "claude":
		return []string{"windows-x64", "windows-arm64", "macos"}
	case "codex":
		return []string{"windows-x64", "macos-arm64"}
	case "antigravity":
		latestHomepageDownloads.Lock()
		ids := make([]string, 0, len(latestHomepageDownloads.antigravity))
		for _, pkg := range latestHomepageDownloads.antigravity {
			ids = append(ids, pkg.ID)
		}
		latestHomepageDownloads.Unlock()
		return ids
	default:
		return nil
	}
}

// TriggerHomepageDownloadSync triggers an immediate background sync for one
// provider (or all providers when provider is empty).
func TriggerHomepageDownloadSync(provider string) error {
	enabled, downloadMode, _ := homepageDownloadsSettings()
	if !enabled {
		return ErrHomepageDownloadsClosed
	}

	targets := homepageDownloadProviders
	if provider != "" {
		valid := false
		for _, p := range homepageDownloadProviders {
			if p == provider {
				valid = true
				break
			}
		}
		if !valid {
			return ErrHomepageDownloadNotFound
		}
		targets = []string{provider}
	}

	prefetchFiles := downloadMode == "proxy"
	for _, p := range targets {
		downloadSyncState.Lock()
		if downloadSyncState.syncing[p] {
			downloadSyncState.Unlock()
			continue
		}
		downloadSyncState.syncing[p] = true
		downloadSyncState.Unlock()

		go func(target string) {
			runSingleProviderSync(context.Background(), target, prefetchFiles)
		}(p)
	}
	return nil
}

// GetHomepageDownloadSyncStatus returns the current sync configuration, cache
// state, and direct download URLs for all supported download tools.
func GetHomepageDownloadSyncStatus() HomepageDownloadSyncStatus {
	enabled, downloadMode, syncMinutes := homepageDownloadsSettings()
	cacheDir := homepageDownloadCacheDir()

	tools := make([]HomepageDownloadToolStatus, 0, len(homepageDownloadProviders))
	for _, provider := range homepageDownloadProviders {
		downloadSyncState.Lock()
		lastChecked := downloadSyncState.lastChecked[provider]
		lastSynced := downloadSyncState.lastSynced[provider]
		lastErr := downloadSyncState.lastError[provider]
		syncing := downloadSyncState.syncing[provider]
		downloadSyncState.Unlock()

		status := HomepageDownloadToolStatus{
			Provider:        provider,
			IntervalMinutes: syncMinutes[provider],
			Syncing:         syncing,
			LastError:       lastErr,
		}
		if !lastChecked.IsZero() {
			t := lastChecked
			status.LastCheckedAt = &t
		}
		if !lastSynced.IsZero() {
			t := lastSynced
			status.LastSyncedAt = &t
		}

		switch provider {
		case "ponyofish":
			status.TotalFiles = 2
			exeMeta, _, hasExe := loadValidHomepageDownloadCache(cacheDir, "ponyofish", "windows-x64")
			_, _, hasManifest := loadValidHomepageDownloadCache(cacheDir, "ponyofish", "manifest")
			if hasExe {
				status.CachedFiles++
				status.Version = exeMeta.Version
				if status.LastSyncedAt == nil && !exeMeta.DownloadedAt.IsZero() {
					t := exeMeta.DownloadedAt
					status.LastSyncedAt = &t
				}
			}
			if hasManifest {
				status.CachedFiles++
			}
			exeURL := "/helper/latest.exe"
			if hasExe && exeMeta.DisplayName != "" {
				exeURL = "/helper/" + exeMeta.DisplayName
			}
			status.DownloadURLs = []HomepageDownload{
				{ID: "windows-x64", Label: "Windows Installer (.exe)", URL: exeURL},
				{ID: "manifest", Label: "Manifest (manifest.json)", URL: "/helper/manifest.json"},
			}
		case "claude":
			ids := []string{"windows-x64", "windows-arm64", "macos"}
			status.TotalFiles = len(ids)
			latestClaudeRelease.Lock()
			status.Version = latestClaudeRelease.version
			latestClaudeRelease.Unlock()
			for _, id := range ids {
				if meta, _, ok := loadValidHomepageDownloadCache(cacheDir, "claude", id); ok {
					status.CachedFiles++
					if status.LastSyncedAt == nil && !meta.DownloadedAt.IsZero() {
						t := meta.DownloadedAt
						status.LastSyncedAt = &t
					}
				}
			}
			status.DownloadURLs = []HomepageDownload{
				{ID: "windows-x64", Label: "Windows x64", URL: "/api/home/downloads/file?provider=claude&id=windows-x64"},
				{ID: "windows-arm64", Label: "Windows ARM64", URL: "/api/home/downloads/file?provider=claude&id=windows-arm64"},
				{ID: "macos", Label: "macOS", URL: "/api/home/downloads/file?provider=claude&id=macos"},
			}
		case "codex":
			ids := []string{"windows-x64", "macos-arm64"}
			status.TotalFiles = len(ids)
			for _, id := range ids {
				if meta, _, ok := loadValidHomepageDownloadCache(cacheDir, "codex", id); ok {
					status.CachedFiles++
					if status.LastSyncedAt == nil && !meta.DownloadedAt.IsZero() {
						t := meta.DownloadedAt
						status.LastSyncedAt = &t
					}
				}
			}
			status.DownloadURLs = []HomepageDownload{
				{ID: "windows-x64", Label: "Windows x64", URL: "/api/home/downloads/file?provider=codex&id=windows-x64"},
				{ID: "macos-arm64", Label: "macOS Apple Silicon", URL: "/api/home/downloads/file?provider=codex&id=macos-arm64"},
			}
		case "antigravity":
			latestHomepageDownloads.Lock()
			agPackages := append([]HomepageDownload(nil), latestHomepageDownloads.antigravity...)
			latestHomepageDownloads.Unlock()
			if len(agPackages) == 0 {
				agPackages = []HomepageDownload{
					{ID: "windows-x64", Label: "Windows x64"},
					{ID: "windows-arm", Label: "Windows ARM64"},
					{ID: "darwin-arm", Label: "macOS Apple Silicon"},
					{ID: "darwin-x64", Label: "macOS Intel"},
				}
			}
			status.TotalFiles = len(agPackages)
			for _, pkg := range agPackages {
				if meta, _, ok := loadValidHomepageDownloadCache(cacheDir, "antigravity", pkg.ID); ok {
					status.CachedFiles++
					if status.LastSyncedAt == nil && !meta.DownloadedAt.IsZero() {
						t := meta.DownloadedAt
						status.LastSyncedAt = &t
					}
				}
				status.DownloadURLs = append(status.DownloadURLs, HomepageDownload{
					ID:    pkg.ID,
					Label: pkg.Label,
					URL:   "/api/home/downloads/file?provider=antigravity&id=" + url.QueryEscape(pkg.ID),
				})
			}
		}

		tools = append(tools, status)
	}

	return HomepageDownloadSyncStatus{
		Enabled:      enabled,
		DownloadMode: downloadMode,
		Tools:        tools,
	}
}

func fetchAntigravityDownloads(ctx context.Context, client *http.Client) ([]HomepageDownload, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://antigravity.google/download/", nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "Mozilla/5.0 (compatible; new-api-homepage-downloads)")

	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("Antigravity download page returned %d", response.StatusCode)
	}

	bodyBytes, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	return parseAntigravityDownloads(bodyBytes)
}

func parseAntigravityDownloads(body []byte) ([]HomepageDownload, error) {
	matches := antigravityDownloadPattern.FindAllStringSubmatch(html.UnescapeString(string(body)), -1)
	labels := map[string]string{
		"windows-x64": "Windows x64",
		"windows-arm": "Windows ARM64",
		"darwin-arm":  "macOS Apple Silicon",
		"darwin-x64":  "macOS Intel",
	}
	packages := make([]HomepageDownload, 0, len(labels))
	seen := make(map[string]struct{}, len(labels))
	for _, match := range matches {
		label, ok := labels[match[1]]
		if !ok {
			continue
		}
		if _, ok := seen[match[1]]; ok {
			continue
		}
		seen[match[1]] = struct{}{}
		packages = append(packages, HomepageDownload{ID: match[1], Label: label, URL: match[0]})
	}
	if len(packages) == 0 {
		return nil, fmt.Errorf("Antigravity page has no supported installer links")
	}
	return packages, nil
}
