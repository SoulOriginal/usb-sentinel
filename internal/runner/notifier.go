// SPDX-License-Identifier: GPL-2.0-or-later

package runner

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"time"
	"usbsentinel/internal/core"
)

const (
	// callTimeout bounds each call to the notification server, as D-Bus's
	// default reply timeout does.
	callTimeout = 25 * time.Second
	// closeBudget is how long stopping waits for the notification server:
	// the call under way and the final closes share it.
	closeBudget = 2 * time.Second
)

// notifier posts and closes notifications in the order the core asks and
// follows what the server's stream says: notifications it closed, and a new
// owner. It keeps the ids it posted that are still open; once ctx ends it
// posts nothing new and closes them, within closeBudget.
type notifier struct {
	n   Notifier
	out chan<- core.Event
	log *slog.Logger
	box *mailbox[any] // core.Notify, core.CloseNotification or an event of the server's stream

	// Only the worker goroutine uses these.
	owner string              // the server the open ids belong to, as last seen
	open  map[uint32]struct{} // posted and not closed
}

func newNotifier(n Notifier, out chan<- core.Event, log *slog.Logger) *notifier {
	return &notifier{n: n, out: out, log: log, box: newMailbox[any](), open: make(map[uint32]struct{})}
}

func (w *notifier) put(job any) { w.box.put(job) }

// run works until ctx ends. Its calls run on calls, which outlives ctx by
// closeBudget: the call under way may still name a notification to close.
func (w *notifier) run(ctx context.Context) {
	calls, release := outlive(ctx, closeBudget)
	defer release()

	for {
		jobs, live := w.box.take(ctx)
		for _, j := range jobs {
			w.do(ctx, calls, j)
		}

		if !live {
			w.closeAll(calls)

			return
		}
	}
}

// do runs one job. Once ctx is done nothing new is posted, and the closes
// asked for are left to closeAll.
func (w *notifier) do(ctx, calls context.Context, job any) {
	switch j := job.(type) {
	case core.Notify:
		if ctx.Err() == nil {
			w.notify(ctx, calls, j)
		}
	case core.CloseNotification:
		if ctx.Err() == nil {
			w.close(calls, j.ID)
		}
	case core.NotificationClosed:
		delete(w.open, j.ID)
	case core.NotifierRestarted:
		w.follow(j.Owner)
	}
}

// notify posts fx and answers with NotificationPosted, which echoes its key
// and token, the id (0 when the post failed) and the server's owner: the one
// that answered, or the one tried. With no owner known the adapter names
// none, and the answer names the one last seen.
func (w *notifier) notify(ctx, calls context.Context, fx core.Notify) {
	cctx, cancel := context.WithTimeout(calls, callTimeout)
	defer cancel()

	id, owner, err := w.n.Notify(cctx, fx.ReplacesID, fx.N)
	if err != nil {
		w.log.Warn("posting a notification failed", "key", fx.Key.External(), "err", err)

		id = 0

		if owner == "" {
			owner = w.owner
		}
	} else {
		w.follow(owner)
		w.open[id] = struct{}{}
	}

	send(ctx, w.out, core.NotificationPosted{Key: fx.Key, Token: fx.Token, ID: id, Owner: owner})
}

func (w *notifier) close(calls context.Context, id uint32) {
	delete(w.open, id)

	cctx, cancel := context.WithTimeout(calls, callTimeout)
	defer cancel()

	if err := w.n.Close(cctx, id); err != nil {
		w.log.Warn("closing a notification failed", "id", id, "err", err)
	}
}

// closeAll closes the open notifications as far as the budget of calls
// reaches; what it does not reach is logged once.
func (w *notifier) closeAll(calls context.Context) {
	ids := slices.Sorted(maps.Keys(w.open))

	for i, id := range ids {
		if calls.Err() != nil {
			w.log.Warn("notifications left open: the notification server did not answer in time", "ids", ids[i:])

			return
		}

		w.close(calls, id)
	}
}

// follow notes the server's owner: the ids posted to an earlier owner died
// with it, and another server may hand them out again.
func (w *notifier) follow(owner string) {
	if owner != w.owner {
		clear(w.open)
		w.owner = owner
	}
}

// outlive returns a context that ends d after ctx does, and release, which
// ends it at once and waits until nothing of it is left running.
func outlive(ctx context.Context, d time.Duration) (context.Context, func()) {
	late, cancel := context.WithCancel(context.WithoutCancel(ctx))
	ended := make(chan struct{})

	stop := context.AfterFunc(ctx, func() {
		defer close(ended)

		t := time.NewTimer(d)
		defer t.Stop()

		select {
		case <-t.C:
			cancel()
		case <-late.Done():
		}
	})

	return late, func() {
		cancel()

		if !stop() {
			<-ended
		}
	}
}
