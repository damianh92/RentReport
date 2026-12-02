// Package bot drives the Telegram side of the add-on: it receives receipts,
// asks for confirmation and runs the archive and delivery pipeline.
package bot

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"rentreport/internal/config"
	"rentreport/internal/lang"
	"rentreport/internal/store"
	"rentreport/internal/telegram"
)

const (
	// pendingTTL is how long an unanswered confirmation stays actionable.
	pendingTTL = 24 * time.Hour
	// pruneInterval is how often expired confirmations are swept.
	pruneInterval = time.Hour
	// initialBackoff and maxBackoff bound the retry delay after a polling
	// failure, so a network outage does not turn into a hot loop.
	initialBackoff = time.Second
	maxBackoff     = time.Minute
	// albumWait is how long polling waits for the rest of an album before
	// treating the photos collected so far as the whole receipt. Telegram
	// sends an album as one message per photo, all at once, so a quiet poll
	// this long means nothing else is coming.
	albumWait = 2 * time.Second
)

// Bot polls Telegram and runs the receipt pipeline.
type Bot struct {
	client    *telegram.Client
	cfg       *config.Config
	t         *lang.Catalog
	store     *store.Store
	archiver  Archiver
	messenger Messenger
	log       *slog.Logger
	now       func() time.Time

	onConnect func(*telegram.User)
	onChange  func()
	self      *telegram.User
	offset    int64
	lastPrune time.Time
	// announcedChats remembers which chats were already told their ID, so an
	// unconfigured bot does not answer every single message.
	announcedChats map[int64]bool
	// albums holds the photos of an album until the album is complete, keyed
	// by its media group ID.
	albums map[string]*album
}

// album is a set of photos or files sent together, still being collected.
type album struct {
	messages []*telegram.Message
	// fresh is set when the last poll brought a message of the album, which
	// means more of it may still be on the way.
	fresh bool
}

// Options configures a Bot.
type Options struct {
	Client    *telegram.Client
	Config    *config.Config
	Store     *store.Store
	Archiver  Archiver
	Messenger Messenger
	Logger    *slog.Logger
	// Now is overridable so tests can pin the rent period.
	Now func() time.Time
	// OnConnect is called once the bot token has been validated.
	OnConnect func(*telegram.User)
	// OnChange is called whenever the stored state moved on, so the Home
	// Assistant entities can be published without waiting for the next tick.
	OnChange func()
}

// New builds a Bot, filling in the placeholder pipeline stages when none are
// supplied.
func New(opts Options) *Bot {
	b := &Bot{
		client:    opts.Client,
		cfg:       opts.Config,
		t:         opts.Config.Lang(),
		store:     opts.Store,
		archiver:  opts.Archiver,
		messenger: opts.Messenger,
		log:       opts.Logger,
		now:       opts.Now,
		onConnect: opts.OnConnect,
		onChange:  opts.OnChange,

		announcedChats: map[int64]bool{},
		albums:         map[string]*album{},
	}
	if b.archiver == nil {
		b.archiver = UnwiredArchiver{}
	}
	if b.messenger == nil {
		b.messenger = UnwiredMessenger{}
	}
	if b.log == nil {
		b.log = slog.Default()
	}
	if b.now == nil {
		b.now = time.Now
	}
	return b
}

// changed reports that the pending confirmations or the receipt history moved
// on. It is what keeps the Home Assistant entities in step with Telegram.
func (b *Bot) changed() {
	if b.onChange != nil {
		b.onChange()
	}
}

// Username returns the bot account name, empty until Run has connected.
func (b *Bot) Username() string {
	if b.self == nil {
		return ""
	}
	return b.self.Username
}

// Run polls Telegram until the context is cancelled. It returns an error only
// for conditions that retrying cannot fix, such as a rejected token.
func (b *Bot) Run(ctx context.Context) error {
	self, err := b.client.GetMe(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("validating bot token: %w", err)
	}
	b.self = self
	b.log.Info("telegram connected", "bot", "@"+self.Username, "id", self.ID)

	if b.onConnect != nil {
		b.onConnect(self)
	}

	if err := b.client.SetCommands(ctx, commandMenu(b.t)); err != nil {
		// Cosmetic only: the commands still work without the menu.
		b.log.Warn("publishing the command menu failed", "error", err)
	}

	b.resumeOffset(ctx)
	b.prune()

	backoff := initialBackoff
	for {
		if ctx.Err() != nil {
			return nil
		}

		wait := time.Duration(0)
		if len(b.albums) > 0 {
			wait = albumWait
		}
		updates, err := b.poll(ctx, wait)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if telegram.IsUnauthorized(err) {
				return fmt.Errorf("telegram rejected the bot token: %w", err)
			}
			b.log.Warn("polling telegram failed", "error", err, "retry_in", backoff)
			if !sleep(ctx, backoff) {
				return nil
			}
			backoff = min(backoff*2, maxBackoff)
			continue
		}
		backoff = initialBackoff

		for _, update := range updates {
			b.handleUpdate(ctx, update)
			b.advanceOffset(update.UpdateID)
		}
		b.settleAlbums(ctx)

		if b.now().Sub(b.lastPrune) >= pruneInterval {
			b.prune()
		}
	}
}

// poll fetches the next updates. A zero wait long polls; anything else is the
// short wait used while an album is still being collected.
func (b *Bot) poll(ctx context.Context, wait time.Duration) ([]telegram.Update, error) {
	if wait == 0 {
		return b.client.GetUpdates(ctx, b.offset)
	}
	return b.client.GetUpdatesWithin(ctx, b.offset, wait)
}

// collect keeps a photo of an album until the rest of the album arrives.
func (b *Bot) collect(msg *telegram.Message) {
	pending, ok := b.albums[msg.MediaGroupID]
	if !ok {
		pending = &album{}
		b.albums[msg.MediaGroupID] = pending
	}
	pending.messages = append(pending.messages, msg)
	pending.fresh = true
}

// settleAlbums turns every album the last poll added nothing to into one
// receipt. It runs after each poll, so an album that arrived in one go waits
// for exactly one more, short, poll.
func (b *Bot) settleAlbums(ctx context.Context) {
	for id, pending := range b.albums {
		if pending.fresh {
			pending.fresh = false
			continue
		}
		delete(b.albums, id)
		b.settleAlbum(ctx, id, pending.messages)
	}
}

// settleAlbum hands a complete album to the receipt flow. Like a single
// update, a panic in it must not take the polling loop down.
func (b *Bot) settleAlbum(ctx context.Context, id string, messages []*telegram.Message) {
	defer func() {
		if recovered := recover(); recovered != nil {
			b.log.Error("album handler panicked", "panic", recovered, "media_group_id", id)
		}
	}()
	b.handleReceipt(ctx, messages)
}

// resumeOffset continues from the persisted offset. On a first run it skips
// whatever piled up before the add-on existed, so old messages are not
// mistaken for new receipts.
func (b *Bot) resumeOffset(ctx context.Context) {
	if saved := b.store.UpdateOffset(); saved > 0 {
		b.offset = saved
		b.log.Debug("resuming telegram polling", "offset", b.offset)
		return
	}

	// Offset -1 asks Telegram for the last pending update only.
	updates, err := b.client.GetUpdates(ctx, -1)
	if err != nil {
		b.log.Warn("could not skip the telegram backlog", "error", err)
		return
	}
	for _, update := range updates {
		b.advanceOffset(update.UpdateID)
	}
	if b.offset > 0 {
		b.log.Info("skipped telegram backlog", "offset", b.offset)
	}
}

func (b *Bot) advanceOffset(updateID int64) {
	if updateID < b.offset {
		return
	}
	b.offset = updateID + 1
	if err := b.store.SetUpdateOffset(b.offset); err != nil {
		b.log.Warn("persisting the telegram offset failed", "error", err)
	}
}

func (b *Bot) prune() {
	b.lastPrune = b.now()

	removed, err := b.store.PrunePending(pendingTTL, b.now())
	if err != nil {
		b.log.Warn("pruning expired confirmations failed", "error", err)
		return
	}
	if removed > 0 {
		b.log.Info("dropped expired confirmations", "count", removed)
		b.changed()
	}
}

// sleep waits for d, reporting false when the context was cancelled first.
func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
