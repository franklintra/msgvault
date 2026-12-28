package cmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.kenn.io/msgvault/internal/api"
	"go.kenn.io/msgvault/internal/config"
	"go.kenn.io/msgvault/internal/scheduler"
	"go.kenn.io/msgvault/internal/slack"
	"go.kenn.io/msgvault/internal/store"
)

const (
	// slackWatchInterval is how often each workspace is asked for its newest
	// messages: one search request, a third of what Slack allows per minute.
	slackWatchInterval = 10 * time.Second
	// slackWatchMaxDelay bounds the wait after repeated failures.
	slackWatchMaxDelay = 5 * time.Minute
	// slackWatchTries is how often a message is imported before it is left to
	// the scheduled sync. Some are never archived (filtered channels).
	slackWatchTries = 2
	// slackWatchIgnore is how long a channel the user has not joined is skipped.
	// Search also returns the messages of those.
	slackWatchIgnore = time.Hour
)

// slackWatch holds what the watcher saw and the job must archive, by source
// identifier.
type slackWatch struct {
	mu      sync.Mutex
	pending map[string][]slack.SearchMatch
	tries   map[string]map[string]int
	ignored map[string]map[string]time.Time
	// running is set while the job imports, so a poll does not queue again what
	// the job is about to store.
	running bool
}

func newSlackWatch() *slackWatch {
	return &slackWatch{
		pending: map[string][]slack.SearchMatch{},
		tries:   map[string]map[string]int{},
		ignored: map[string]map[string]time.Time{},
	}
}

// candidates drops the hits that need no import and forgets the messages that
// left the result page.
func (w *slackWatch) candidates(identifier string, hits []slack.SearchMatch, now time.Time) []slack.SearchMatch {
	w.mu.Lock()
	defer w.mu.Unlock()
	kept := make(map[string]int, len(hits))
	var fresh []slack.SearchMatch
	for _, hit := range hits {
		id := hit.SourceMessageID()
		tries := w.tries[identifier][id]
		if tries > 0 {
			kept[id] = tries
		}
		if tries < slackWatchTries && !now.Before(w.ignored[identifier][hit.ChannelID]) {
			fresh = append(fresh, hit)
		}
	}
	w.tries[identifier] = kept
	return fresh
}

// queue stores the hits the archive lacks for the job and reports whether there
// are any.
func (w *slackWatch) queue(identifier string, fresh []slack.SearchMatch, archived map[string]int64) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	var missing []slack.SearchMatch
	for _, hit := range fresh {
		id := hit.SourceMessageID()
		if _, ok := archived[id]; ok {
			w.tries[identifier][id] = slackWatchTries
			continue
		}
		missing = append(missing, hit)
	}
	if len(missing) == 0 {
		delete(w.pending, identifier)
		return false
	}
	w.pending[identifier] = missing
	return true
}

func (w *slackWatch) setRunning(running bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.running = running
}

func (w *slackWatch) isRunning() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.running
}

func (w *slackWatch) take() map[string][]slack.SearchMatch {
	w.mu.Lock()
	defer w.mu.Unlock()
	pending := w.pending
	w.pending = map[string][]slack.SearchMatch{}
	for identifier, hits := range pending {
		if w.tries[identifier] == nil {
			w.tries[identifier] = map[string]int{}
		}
		for _, hit := range hits {
			w.tries[identifier][hit.SourceMessageID()]++
		}
	}
	return pending
}

func (w *slackWatch) ignore(identifier string, channels []string, until time.Time) {
	if len(channels) == 0 {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ignored[identifier] == nil {
		w.ignored[identifier] = map[string]time.Time{}
	}
	for _, channel := range channels {
		w.ignored[identifier][channel] = until
	}
}

// poll asks one workspace for its newest messages and queues the ones the
// archive lacks.
func (w *slackWatch) poll(ctx context.Context, st *store.Store, src *store.Source, client *slack.Client) (bool, error) {
	if w.isRunning() {
		return false, nil
	}
	now := time.Now()
	hits, err := client.LatestMessages(ctx, now)
	if err != nil {
		return false, err
	}
	fresh := w.candidates(src.Identifier, hits, now)
	if len(fresh) == 0 {
		return false, nil
	}
	ids := make([]string, len(fresh))
	for i, hit := range fresh {
		ids[i] = hit.SourceMessageID()
	}
	archived, err := st.MessageExistsBatchContext(ctx, src.ID, ids)
	if err != nil {
		return false, fmt.Errorf("check archived Slack messages: %w", err)
	}
	return w.queue(src.Identifier, fresh, archived), nil
}

// run is the job: it imports what the watcher queued and nothing else.
func (w *slackWatch) run(ctx context.Context, st *store.Store) error {
	w.setRunning(true)
	defer w.setRunning(false)
	pending := w.take()
	if len(pending) == 0 {
		return nil
	}
	state := invocationFromContext(ctx)
	if state == nil || state.cfg == nil {
		return errors.New("configuration is unavailable")
	}
	cfg := state.cfg
	sources, err := resolveSlackSyncSources(ctx, st, "")
	if err != nil {
		return err
	}
	var errs []error
	for _, src := range sources {
		hits := pending[src.Identifier]
		teamID, userID, ok := splitSlackIdentifier(src.Identifier)
		if len(hits) == 0 || !ok {
			continue
		}
		client, err := slack.LoadClient("", cfg.TokensDir(), teamID, userID)
		if err != nil {
			errs = append(errs, fmt.Errorf("slack %s: %w", teamID, err))
			continue
		}
		opts := slackImportOptions(teamID, userID, cfg)
		opts.NewMessages = hits
		sum, err := slack.NewImporter(st, client, teamID).Import(ctx, opts)
		if err != nil {
			errs = append(errs, fmt.Errorf("slack %s: %w", teamID, err))
		}
		if sum != nil {
			w.ignore(src.Identifier, sum.UnavailableChannels, time.Now().Add(slackWatchIgnore))
			state.logger.Info("new Slack messages archived", "source_id", src.ID, "seen", len(hits),
				"added", sum.MessagesAdded, "newest_age", slackHitAge(hits[0], time.Now()))
		}
	}
	return errors.Join(append(errs, rebuildCacheAfterScheduledSync(context.WithoutCancel(ctx), "slack"))...)
}

func slackHitAge(hit slack.SearchMatch, now time.Time) time.Duration {
	seconds, _, _ := strings.Cut(hit.TS, ".")
	unix, err := strconv.ParseInt(seconds, 10, 64)
	if err != nil {
		return 0
	}
	return now.Sub(time.Unix(unix, 0)).Round(time.Second)
}

type slackWatchRuntime struct {
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func (r *slackWatchRuntime) Stop() {
	if r == nil {
		return
	}
	r.cancel()
	r.wg.Wait()
}

// startSlackWatch follows every registered workspace while Slack has a schedule.
// Slack pushes events only to apps set up for them, so it asks instead. The
// scheduled sync still covers whatever search does not return.
func startSlackWatch(ctx context.Context, cfg *config.Config, st *store.Store, sched *scheduler.Scheduler, watch *slackWatch, logger *slog.Logger) *slackWatchRuntime {
	if !cfg.Slack.Enabled || cfg.Slack.Schedule == "" {
		return nil
	}
	sources, err := resolveSlackSyncSources(ctx, st, "")
	if err != nil {
		logger.Warn("Slack watch not started; scheduled sync continues", "error", err)
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	rt := &slackWatchRuntime{cancel: cancel}
	for _, src := range sources {
		teamID, userID, ok := splitSlackIdentifier(src.Identifier)
		if !ok {
			continue
		}
		rt.wg.Go(func() {
			watchSlackWorkspace(ctx, src, st, sched, watch, logger, func() (*slack.Client, error) {
				return slack.LoadClient("", cfg.TokensDir(), teamID, userID)
			})
		})
	}
	return rt
}

func watchSlackWorkspace(ctx context.Context, src *store.Source, st *store.Store, sched *scheduler.Scheduler, watch *slackWatch, logger *slog.Logger, load func() (*slack.Client, error)) {
	var client *slack.Client
	delay := slackWatchInterval
	connected := false
	for waitEmailPushRetry(ctx, delay) {
		var err error
		if client == nil {
			client, err = load()
		}
		queued := false
		if err == nil {
			queued, err = watch.poll(ctx, st, src, client)
		}
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			// Reload the credentials: the token may have been replaced.
			client, connected = nil, false
			delay = min(2*delay, slackWatchMaxDelay)
			logger.Warn("Slack watch failed; scheduled sync continues", "source_id", src.ID, "retry_in", delay, "error", err)
			continue
		}
		if !connected {
			connected = true
			logger.Info("Slack watch connected", "source_id", src.ID)
		}
		delay = slackWatchInterval
		if !queued {
			continue
		}
		if _, err := sched.StartJob(api.SlackNewJobName, false); err != nil {
			logger.Warn("could not start the new Slack messages job", "error", err)
		}
	}
}
