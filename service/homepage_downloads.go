package service

import (
	"context"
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
	homepageDownloadsCacheTTL = 12 * time.Hour
	// A failed lookup with nothing cached is retried sooner so one outage or
	// rate-limited window does not hide the packages for the full cache TTL.
	homepageDownloadsRetryTTL       = 5 * time.Minute
	homepageDownloadTransferTimeout = 30 * time.Minute
)

var ErrHomepageDownloadNotFound = errors.New("homepage download not found")

type HomepageDownload struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	URL   string `json:"url"`
}

type HomepageDownloads struct {
	CCSwitch    []HomepageDownload `json:"cc_switch,omitempty"`
	Antigravity []HomepageDownload `json:"antigravity,omitempty"`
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
	downloads HomepageDownloads
	expiresAt time.Time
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
	SourceURL       string    `json:"source_url"`
	FinalURL        string    `json:"final_url,omitempty"`
	FileName        string    `json:"file_name"`
	DisplayName     string    `json:"display_name"`
	ContentType     string    `json:"content_type,omitempty"`
	ETag            string    `json:"etag,omitempty"`
	LastModified    string    `json:"last_modified,omitempty"`
	Size            int64     `json:"size"`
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

	homepageDownloadFlightMu sync.Mutex
	homepageDownloadFlights  = make(map[string]*homepageDownloadFlight)
	homepageDownloadFileSeq  atomic.Uint64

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
	if !now.Before(latestHomepageDownloads.expiresAt) {
		client := &http.Client{Timeout: 8 * time.Second}
		updated := HomepageDownloads{}
		if packages, err := fetchCCSwitchDownloads(ctx, client); err == nil {
			updated.CCSwitch = packages
		} else {
			updated.CCSwitch = latestHomepageDownloads.downloads.CCSwitch
		}
		if packages, err := fetchAntigravityDownloads(ctx, client); err == nil {
			updated.Antigravity = packages
		} else {
			updated.Antigravity = latestHomepageDownloads.downloads.Antigravity
		}
		latestHomepageDownloads.downloads = updated
		latestHomepageDownloads.expiresAt = now.Add(homepageDownloadsCacheTTL)
		if len(updated.CCSwitch) == 0 || len(updated.Antigravity) == 0 {
			latestHomepageDownloads.expiresAt = now.Add(homepageDownloadsRetryTTL)
		}
	}

	return HomepageDownloads{
		CCSwitch:    append([]HomepageDownload(nil), latestHomepageDownloads.downloads.CCSwitch...),
		Antigravity: append([]HomepageDownload(nil), latestHomepageDownloads.downloads.Antigravity...),
	}
}

// HomepageDownloadsEnabled reports whether the homepage uses the simple style,
// the only style whose pages list and proxy client downloads. Other styles keep
// the download endpoints closed so nobody can spend server traffic through them.
func HomepageDownloadsEnabled() bool {
	common.OptionMapRWMutex.RLock()
	raw := common.OptionMap["HomePageStyleConfig"]
	common.OptionMapRWMutex.RUnlock()
	var config struct {
		Style string `json:"style"`
	}
	if err := common.UnmarshalJsonStr(raw, &config); err != nil {
		return false
	}
	return config.Style == "simple"
}

func homepageDownloadCacheDir() string {
	if envDir := strings.TrimSpace(os.Getenv("HOMEPAGE_DOWNLOAD_CACHE_DIR")); envDir != "" {
		return envDir
	}
	if diskCachePath := strings.TrimSpace(common.GetDiskCachePath()); diskCachePath != "" {
		return filepath.Join(diskCachePath, "homepage-downloads")
	}
	return filepath.Join(os.TempDir(), "new-api-homepage-downloads")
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
	return now.Before(meta.CheckedAt.Add(homepageDownloadsCacheTTL))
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
	return &HomepageDownloadFile{
		File:               file,
		Filename:           filename,
		ContentDisposition: mime.FormatMediaType("attachment", map[string]string{"filename": filename}),
		ContentType:        contentType,
		ETag:               meta.ETag,
		ModTime:            modTime,
	}, nil
}

// OpenCachedHomepageDownload serves the requested installer from the local disk
// cache, downloading from the official publisher only when the package is not
// cached yet or when an upstream update is confirmed.
func OpenCachedHomepageDownload(ctx context.Context, provider, id string) (*HomepageDownloadFile, error) {
	if !isSafeHomepageDownloadKeyPart(provider) || !isSafeHomepageDownloadKeyPart(id) {
		return nil, ErrHomepageDownloadNotFound
	}
	cacheDir := homepageDownloadCacheDir()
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
	case "cc_switch", "antigravity":
		downloads := getLatestHomepageDownloads(ctx)
		packages := downloads.CCSwitch
		if provider == "antigravity" {
			packages = downloads.Antigravity
		}
		for _, download := range packages {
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
		"cc_switch":   {"github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com"},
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
			latestClaudeRelease.expiresAt = now.Add(homepageDownloadsCacheTTL)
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

func fetchCCSwitchDownloads(ctx context.Context, client *http.Client) ([]HomepageDownload, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/farion1231/cc-switch/releases/latest", nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("User-Agent", "new-api-homepage-downloads")

	response, err := client.Do(request)
	if err == nil {
		defer response.Body.Close()
		if response.StatusCode >= http.StatusOK && response.StatusCode < http.StatusMultipleChoices {
			body, readErr := io.ReadAll(response.Body)
			if readErr != nil {
				return nil, readErr
			}
			return parseCCSwitchRelease(body)
		}
	}

	// The anonymous GitHub API allows 60 requests an hour per IP, which a
	// shared egress IP exhausts quickly. The releases/latest page redirect is
	// not counted against that limit and names the latest stable tag, and the
	// installer names follow a fixed pattern under that tag.
	tagRequest, err := http.NewRequestWithContext(ctx, http.MethodHead, "https://github.com/farion1231/cc-switch/releases/latest", nil)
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
	return ccSwitchDownloadsForReleasePage(tagResponse.Header.Get("Location"))
}

var ccSwitchReleaseTagPattern = regexp.MustCompile(`^https://github\.com/farion1231/cc-switch/releases/tag/(v[0-9]+(?:\.[0-9]+)*)$`)

var ccSwitchPackages = []struct{ suffix, id, label string }{
	{"-Windows.msi", "windows-x64", "Windows x64"},
	{"-Windows-arm64.msi", "windows-arm64", "Windows ARM64"},
	{"-macOS.dmg", "macos", "macOS"},
	{"-Linux-x86_64.AppImage", "linux-x64", "Linux x64 (.AppImage)"},
	{"-Linux-arm64.AppImage", "linux-arm64", "Linux ARM64 (.AppImage)"},
}

func ccSwitchDownloadsForReleasePage(location string) ([]HomepageDownload, error) {
	match := ccSwitchReleaseTagPattern.FindStringSubmatch(location)
	if match == nil {
		return nil, fmt.Errorf("CC Switch latest release redirect is not a stable tag")
	}
	tag := match[1]
	packages := make([]HomepageDownload, 0, len(ccSwitchPackages))
	for _, platform := range ccSwitchPackages {
		packages = append(packages, HomepageDownload{
			ID:    platform.id,
			Label: platform.label,
			URL:   "https://github.com/farion1231/cc-switch/releases/download/" + tag + "/CC-Switch-" + tag + platform.suffix,
		})
	}
	return packages, nil
}

func parseCCSwitchRelease(body []byte) ([]HomepageDownload, error) {
	var release struct {
		Draft      bool `json:"draft"`
		Prerelease bool `json:"prerelease"`
		Assets     []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := common.Unmarshal(body, &release); err != nil {
		return nil, err
	}
	if release.Draft || release.Prerelease {
		return nil, fmt.Errorf("CC Switch latest release is not stable")
	}

	packages := make([]HomepageDownload, 0, len(ccSwitchPackages))
	for _, asset := range release.Assets {
		for _, platform := range ccSwitchPackages {
			if !strings.HasSuffix(asset.Name, platform.suffix) || !strings.HasPrefix(asset.URL, "https://github.com/farion1231/cc-switch/releases/download/") {
				continue
			}
			packages = append(packages, HomepageDownload{ID: platform.id, Label: platform.label, URL: asset.URL})
			break
		}
	}
	if len(packages) == 0 {
		return nil, fmt.Errorf("CC Switch release has no supported installer assets")
	}
	return packages, nil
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
		"linux-x64":   "Linux x64 (.tar.gz)",
		"linux-arm":   "Linux ARM64 (.tar.gz)",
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
