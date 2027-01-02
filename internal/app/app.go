package app

import (
	"bytes"
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"strings"
	"sync"
	"time"

	"holyarrs-plugin-channels-dvr/internal/channels"
	"holyarrs-plugin-channels-dvr/internal/config"
	"holyarrs-plugin-channels-dvr/internal/dvrsource"
	"holyarrs-plugin-channels-dvr/internal/holyarrs"
	"holyarrs-plugin-channels-dvr/internal/importer"
	"holyarrs-plugin-channels-dvr/internal/match"
	"holyarrs-plugin-channels-dvr/internal/reqwatch"
	"holyarrs-plugin-channels-dvr/internal/scanner"
)

//go:embed web/*
var webFS embed.FS

// App wires together the Channels DVR client/cache, HolyArrs hooks, and embedded UI.
type App struct {
	cfg      config.Config
	dvr      *channels.Client
	cache    *channels.Cache
	ha       *holyarrs.Client
	filter   *match.SourceFilter
	importer *importer.Manager
	scanner  *scanner.Manager
	reqwatch *reqwatch.Manager
	source   *dvrsource.Handler
	nonces   *nonceStore
	activity *activityLog
	log      *slog.Logger
	now      func() time.Time

	stdin          io.Reader
	runCtx         context.Context
	refreshCh      chan struct{}
	reqCh          chan struct{}
	widgetMu       sync.Mutex
	lastWidgetJSON []byte
}

// SetStdin configures the reader used for HolyArrs plugin event lines.
func (a *App) SetStdin(r io.Reader) {
	a.stdin = r
}

// New constructs an App ready to run against HolyArrs and Channels DVR.
func New(cfg config.Config, log *slog.Logger) *App {
	if log == nil {
		log = slog.Default()
	}
	act := newActivityLog(100)
	log = slog.New(act.wrap(log.Handler()))
	dvr := channels.NewClient(cfg.ChannelsURL)
	cache := channels.NewCache(dvr)
	ha := holyarrs.NewClient(cfg.HolyArrsTarget, cfg.HolyArrsToken)
	filter := match.NewSourceFilter(cfg.ExcludeSources)
	imp := importer.NewManager(cfg, dvr, cache, ha, log)
	sc := scanner.NewManager(cfg, dvr, cache, ha, filter, log)
	rw := reqwatch.NewManager(cfg, dvr, cache, ha, filter, log)
	imp.SetUpgradeCheck(sc.IsUpgradeJob)
	imp.SetAutoJobCheck(func(jobID string) bool { return sc.IsAutoJob(jobID) || rw.IsAutoJob(jobID) })
	loc := cfg.Location()
	return &App{
		cfg:       cfg,
		dvr:       dvr,
		cache:     cache,
		ha:        ha,
		filter:    filter,
		importer:  imp,
		scanner:   sc,
		reqwatch:  rw,
		source:    dvrsource.NewHandler(cfg, dvr, cache, filter),
		nonces:    newNonceStore(),
		activity:  act,
		log:       log,
		now:       func() time.Time { return time.Now().In(loc) },
		runCtx:    context.Background(),
		refreshCh: make(chan struct{}, 1),
		reqCh:     make(chan struct{}, 1),
	}
}

// Run declares pages, primes the cache/widget, and serves hooks until ctx is canceled.
func (a *App) Run(ctx context.Context) error {
	a.runCtx = ctx
	// Retry briefly on startup because HolyArrs can answer 503 while booting plugin hooks.
	for attempt, wait := range []time.Duration{0, time.Second, 2 * time.Second, 3 * time.Second, 5 * time.Second} {
		if wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
			}
		}
		if err := a.declarePages(ctx); err == nil {
			break
		} else if attempt == 4 {
			a.log.Warn("failed to declare pages on startup", "err", err)
		}
	}

	snap := a.refreshCache(ctx)
	a.log.Info("channels-dvr started", "connected", snap.Connected, "jobs", len(snap.Jobs), "files", len(snap.Files))
	a.updateHomeWidget(ctx, snap)
	a.importer.Sync(ctx)

	var wg sync.WaitGroup
	wg.Add(8)
	go func() { defer wg.Done(); a.refreshLoop(ctx) }()
	go func() { defer wg.Done(); a.scanLoop(ctx) }()
	go func() { defer wg.Done(); a.reqLoop(ctx) }()
	go func() { defer wg.Done(); a.dvr.WatchEvents(ctx, func(string) { a.triggerRefresh() }) }()
	go func() { defer wg.Done(); a.pollLoop(ctx, "sections", a.handleSectionJob) }()
	go func() { defer wg.Done(); a.pollLoop(ctx, "pages", a.handlePageJob) }()
	go func() { defer wg.Done(); a.pollLoop(ctx, "releases", a.handleReleaseJob) }()
	go func() { defer wg.Done(); a.pollLoop(ctx, "downloader", a.handleDownloaderJob) }()
	if a.stdin != nil {
		// Stdin read may block until process exit; run detached from wg.
		go holyarrs.WatchEvents(ctx, a.stdin, a.handleHolyArrsEvent)
	}

	<-ctx.Done()
	wg.Wait()
	return nil
}

func (a *App) scanLoop(ctx context.Context) {
	// Delay initial scan slightly so startup and UI hooks stay responsive.
	delay := time.NewTimer(15 * time.Second)
	select {
	case <-ctx.Done():
		delay.Stop()
		return
	case <-delay.C:
	}
	if res := a.scanner.Scan(ctx); res.AutoScheduled > 0 {
		a.updateHomeWidget(ctx, a.cache.Snapshot())
	}

	ticker := time.NewTicker(4 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if res := a.scanner.Scan(ctx); res.AutoScheduled > 0 {
				a.updateHomeWidget(ctx, a.cache.Snapshot())
			}
		}
	}
}

func (a *App) declarePages(ctx context.Context) error {
	secWeight := 3
	itemWeight := 0
	pages := []holyarrs.PageDecl{
		{
			ID:    "dvr",
			Title: "Channels DVR",
			File:  "dvr.html",
			Sidebar: &holyarrs.PageSidebar{
				Section:       "live-tv",
				Heading:       "Live TV",
				SectionWeight: &secWeight,
				Weight:        &itemWeight,
			},
		},
		{
			ID:       "record",
			Title:    "Record via Channels DVR",
			File:     "record.html",
			OnTitles: []string{"movie", "show", "episode"},
		},
	}
	return a.ha.DeclarePages(ctx, pages)
}

func (a *App) triggerRefresh() {
	select {
	case a.refreshCh <- struct{}{}:
	default:
	}
}

func (a *App) refreshCache(ctx context.Context) channels.Snapshot {
	snap := a.cache.Refresh(ctx)
	if len(snap.Devices) > 0 {
		a.filter.SetDevices(snap.Devices)
	}
	a.filter.NoteJobs(snap.Jobs, snap.Files, a.now())
	return snap
}

func (a *App) refreshLoop(ctx context.Context) {
	ticker := time.NewTicker(60 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			snap := a.refreshCache(ctx)
			a.updateHomeWidget(ctx, snap)
			a.importer.Sync(ctx)
		case <-a.refreshCh:
			// Debounce bursts of SSE events from Channels DVR.
			timer := time.NewTimer(2 * time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			snap := a.refreshCache(ctx)
			a.updateHomeWidget(ctx, snap)
			a.importer.Sync(ctx)
		}
	}
}

func (a *App) triggerReqSync() {
	select {
	case a.reqCh <- struct{}{}:
	default:
	}
}

func (a *App) handleHolyArrsEvent(ev holyarrs.EventLine) {
	switch ev.Event {
	case "request.made", "request.approved", "request.declined", "request.available", "missed":
		a.log.Debug("holyarrs event received", "event", strings.NewReplacer("\r", " ", "\n", " ").Replace(ev.Event))
		a.triggerReqSync()
	}
}

func (a *App) reqLoop(ctx context.Context) {
	delay := time.NewTimer(10 * time.Second)
	select {
	case <-ctx.Done():
		delay.Stop()
		return
	case <-delay.C:
	}
	a.reqwatch.Sync(ctx)
	a.updateHomeWidget(ctx, a.cache.Snapshot())

	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.reqwatch.Sync(ctx)
			a.updateHomeWidget(ctx, a.cache.Snapshot())
		case <-a.reqCh:
			timer := time.NewTimer(2 * time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			a.reqwatch.Sync(ctx)
			a.updateHomeWidget(ctx, a.cache.Snapshot())
		}
	}
}

func (a *App) updateHomeWidget(ctx context.Context, snap channels.Snapshot) {
	card := BuildHomeWidget(a.now(), snap, a.reqwatch.AiringSoonCount())
	b, err := json.Marshal(card)
	if err == nil {
		a.widgetMu.Lock()
		same := bytes.Equal(b, a.lastWidgetJSON)
		a.widgetMu.Unlock()
		if same {
			return
		}
	}
	wCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := a.ha.PutHomeWidget(wCtx, card); err != nil {
		if ctx.Err() == nil {
			a.log.Debug("home widget update failed", "err", err)
		}
		return
	}
	if b != nil {
		a.widgetMu.Lock()
		a.lastWidgetJSON = b
		a.widgetMu.Unlock()
	}
}

func (a *App) pollLoop(ctx context.Context, hook string, handler func(context.Context, holyarrs.Job)) {
	backoff := time.Second
	for ctx.Err() == nil {
		job, wait, err := a.ha.PollHook(ctx, hook)
		if errors.Is(err, holyarrs.ErrNoJob) {
			backoff = time.Second
			continue
		}
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			sleepFor := backoff
			if wait > sleepFor {
				sleepFor = wait
			}
			timer := time.NewTimer(sleepFor)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = time.Second
		handler(ctx, job)
	}
}

func (a *App) handleSectionJob(ctx context.Context, job holyarrs.Job) {
	if job.Op != "section" {
		_ = a.ha.AnswerHook(ctx, "sections", job.ID, nil, "")
		return
	}
	var in struct {
		TitleID int64 `json:"title_id"`
	}
	if err := json.Unmarshal(job.Payload, &in); err != nil || in.TitleID <= 0 {
		_ = a.ha.AnswerHook(ctx, "sections", job.ID, nil, "")
		return
	}

	// Keep strictly under HolyArrs' 2s title-section timeout.
	sCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()

	res, err := a.matchLibraryTitle(sCtx, in.TitleID, "")
	if err != nil {
		_ = a.ha.AnswerHook(ctx, "sections", job.ID, nil, "")
		return
	}
	card := BuildTitleCard(a.now(), res)
	_ = a.ha.AnswerHook(ctx, "sections", job.ID, card, "")
}

func (a *App) handlePageJob(ctx context.Context, job holyarrs.Job) {
	if job.Op != "file" {
		_ = a.ha.AnswerHook(ctx, "pages", job.ID, holyarrs.FeedAnswer{Status: 404}, "")
		return
	}
	var in struct {
		Path   string           `json:"path"`
		Viewer *holyarrs.Viewer `json:"viewer"`
	}
	if err := json.Unmarshal(job.Payload, &in); err != nil || in.Path == "" {
		_ = a.ha.AnswerHook(ctx, "pages", job.ID, holyarrs.FeedAnswer{Status: 400}, "")
		return
	}

	if ans, ok := a.handleRPC(ctx, in.Path, in.Viewer); ok {
		_ = a.ha.AnswerHook(ctx, "pages", job.ID, ans, "")
		return
	}
	ans := a.serveStatic(in.Path, in.Viewer)
	_ = a.ha.AnswerHook(ctx, "pages", job.ID, ans, "")
}

func (a *App) handleReleaseJob(ctx context.Context, job holyarrs.Job) {
	if job.Op != "fetch" {
		_ = a.ha.AnswerHook(ctx, "releases", job.ID, nil, "unsupported releases op")
		return
	}
	var call dvrsource.FeedCall
	if err := json.Unmarshal(job.Payload, &call); err != nil {
		_ = a.ha.AnswerHook(ctx, "releases", job.ID, nil, "invalid fetch payload")
		return
	}
	rCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ans := a.source.HandleReleaseFetch(rCtx, call)
	_ = a.ha.AnswerHook(ctx, "releases", job.ID, ans, "")
}

func (a *App) handleDownloaderJob(ctx context.Context, job holyarrs.Job) {
	dCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	data, errMsg := a.source.HandleDownloaderOp(dCtx, job.Op, job.Payload)
	_ = a.ha.AnswerHook(ctx, "downloader", job.ID, data, errMsg)
}

func (a *App) serveStatic(name string, viewer *holyarrs.Viewer) holyarrs.FeedAnswer {
	if strings.Contains(name, "..") || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") {
		return holyarrs.FeedAnswer{Status: 404}
	}
	data, err := fs.ReadFile(webFS, "web/"+name)
	if err != nil {
		return holyarrs.FeedAnswer{Status: 404}
	}
	if strings.HasSuffix(name, ".html") {
		isOwner := viewer != nil && viewer.Owner
		nonce := ""
		if viewer != nil && viewer.ID > 0 {
			nonce = a.nonces.issue(viewer.ID)
		}
		boot, _ := json.Marshal(struct {
			Nonce       string `json:"nonce"`
			IsOwner     bool   `json:"isOwner"`
			ChannelsURL string `json:"channelsURL"`
		}{
			Nonce:       nonce,
			IsOwner:     isOwner,
			ChannelsURL: a.cfg.ChannelsURL,
		})
		meta := `<meta name="cdvr-boot" content="` + base64.StdEncoding.EncodeToString(boot) + `">`
		s := string(data)
		if idx := strings.Index(s, "</head>"); idx >= 0 {
			data = []byte(s[:idx] + meta + "\n" + s[idx:])
		}
	}
	return holyarrs.FeedAnswer{
		Status: 200,
		Type:   contentType(name),
		Body:   data,
	}
}

func (a *App) matchLibraryTitle(ctx context.Context, titleID int64, hintKind string) (match.MatchResult, error) {
	sum, err := a.ha.GetTitle(ctx, titleID)
	if err != nil {
		return match.MatchResult{}, err
	}
	kind := sum.Kind
	if kind == "" {
		kind = hintKind
	}
	snap := a.cache.Snapshot()
	if snap.UpdatedAt.IsZero() {
		snap = a.cache.Refresh(ctx)
	}
	airings, _ := a.cache.SearchTitleAirings(ctx, sum.Name, kind, sum.Year)
	lt := match.LibraryTitle{
		ID:   sum.ID,
		Kind: kind,
		Name: sum.Name,
		Year: sum.Year,
	}
	res := match.MatchTitle(a.now(), lt, snap.Jobs, snap.Rules, airings, a.filter)
	// Best-effort copy check for movie upgrade badges (never blocks matching on error).
	if strings.ToLower(kind) == "movie" && len(res.Airings) > 0 {
		if copies, err := a.ha.GetTitleCopies(ctx, sum.ID); err == nil {
			bestRes := 0
			bestSrc := ""
			for _, cf := range copies.Files {
				if cf.State != "present" {
					continue
				}
				if cf.Quality.Resolution >= bestRes {
					bestRes = cf.Quality.Resolution
					bestSrc = cf.Quality.Source
				}
			}
			for i := range res.Airings {
				ar := &res.Airings[i]
				// Look up cached airing to compute quality accurately.
				est := match.EstimateQuality(channels.Airing{Tags: []string{ar.QualityLabel}, Duration: ar.Duration, Categories: []string{ar.Category}})
				ar.LikelyUpgrade = match.LikelyUpgrade(bestRes, bestSrc, est)
			}
		}
	}
	return res, nil
}

func contentType(name string) string {
	switch {
	case strings.HasSuffix(name, ".html"):
		return "text/html; charset=utf-8"
	case strings.HasSuffix(name, ".js"):
		return "text/javascript; charset=utf-8"
	case strings.HasSuffix(name, ".css"):
		return "text/css; charset=utf-8"
	case strings.HasSuffix(name, ".svg"):
		return "image/svg+xml"
	case strings.HasSuffix(name, ".json"):
		return "application/json"
	default:
		return "application/octet-stream"
	}
}
