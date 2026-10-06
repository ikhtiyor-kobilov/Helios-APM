package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// Dispatcher sends one message to a set of channels and records what happened.
//
// Retries are bounded and in-process rather than a durable queue. The reason is
// what a notification is worth after a delay: an alert delivered twenty minutes
// late is noise, and a queue that guarantees eventual delivery mostly
// guarantees a message arriving after the incident it describes is over. Three
// attempts over a few seconds covers the failure that is actually common — a
// chat API rate limit or a dropped connection — and anything longer is recorded
// as a failure an operator can see.
type Dispatcher struct {
	senders  map[string]Sender
	recorder Recorder
	logger   *slog.Logger
	// attempts and backoff are fields so a test does not wait real seconds.
	attempts int
	backoff  time.Duration
	sleep    func(time.Duration)
}

// DispatcherOptions configures a Dispatcher.
type DispatcherOptions struct {
	Senders  []Sender
	Recorder Recorder
	Logger   *slog.Logger
	Attempts int
	Backoff  time.Duration
	Sleep    func(time.Duration)
}

const (
	defaultAttempts = 3
	defaultBackoff  = 2 * time.Second
)

func NewDispatcher(opts DispatcherOptions) *Dispatcher {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Attempts <= 0 {
		opts.Attempts = defaultAttempts
	}
	if opts.Backoff <= 0 {
		opts.Backoff = defaultBackoff
	}
	if opts.Sleep == nil {
		opts.Sleep = time.Sleep
	}

	senders := make(map[string]Sender, len(opts.Senders))
	for _, sender := range opts.Senders {
		senders[sender.Kind()] = sender
	}
	return &Dispatcher{
		senders: senders, recorder: opts.Recorder, logger: opts.Logger,
		attempts: opts.Attempts, backoff: opts.Backoff, sleep: opts.Sleep,
	}
}

// Kinds lists the channel kinds this build can deliver to, so the API can
// refuse a channel nobody could send through at the moment it is created
// rather than at the moment it is needed.
func (d *Dispatcher) Kinds() []string {
	kinds := make([]string, 0, len(d.senders))
	for kind := range d.senders {
		kinds = append(kinds, kind)
	}
	return kinds
}

// Dispatch delivers to every enabled channel and returns the first failure, if
// any. Delivery to one channel never stops delivery to another: the whole point
// of configuring two is that one of them may be down.
func (d *Dispatcher) Dispatch(ctx context.Context, channels []Channel, message Message, notification, groupKey string) error {
	var firstErr error
	for _, channel := range channels {
		if !channel.Enabled {
			continue
		}
		if err := d.deliver(ctx, channel, message, notification, groupKey); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (d *Dispatcher) deliver(ctx context.Context, channel Channel, message Message, notification, groupKey string) error {
	sender, ok := d.senders[channel.Kind]
	if !ok {
		err := fmt.Errorf("notify: no sender for channel kind %q", channel.Kind)
		d.record(ctx, channel, message, notification, groupKey, 0, err)
		return err
	}

	var err error
	for attempt := 1; attempt <= d.attempts; attempt++ {
		err = sender.Send(ctx, channel, message)
		if err == nil {
			d.record(ctx, channel, message, notification, groupKey, attempt, nil)
			return nil
		}
		// A context that is done will not become undone by waiting, and a
		// refusal the channel calls permanent — a bad token, a chat the bot was
		// removed from — is not worth three attempts either.
		if ctx.Err() != nil || errors.Is(err, ErrPermanent) {
			break
		}
		if attempt < d.attempts {
			d.sleep(time.Duration(attempt) * d.backoff)
		}
	}

	d.logger.Warn("notification could not be delivered",
		"channel", channel.Name, "kind", channel.Kind, "error", err)
	d.record(ctx, channel, message, notification, groupKey, d.attempts, err)
	return err
}

func (d *Dispatcher) record(ctx context.Context, channel Channel, message Message, notification, groupKey string, attempts int, err error) {
	if d.recorder == nil {
		return
	}

	delivery := Delivery{
		ChannelID: channel.ID, Fingerprint: message.Fingerprint, GroupKey: groupKey,
		Notification: notification, Status: StatusSent, Attempts: attempts,
		Payload: strings.TrimSpace(message.Title + "\n" + message.Text()),
	}
	if err != nil {
		delivery.Status, delivery.LastError = StatusFailed, err.Error()
	} else {
		now := time.Now().UTC()
		delivery.DeliveredAt = &now
	}

	// The receipt is written with its own context: the request or tick that
	// produced the notification may already be cancelled, and a delivery that
	// happened must still be recorded as having happened.
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := d.recorder.RecordDelivery(recordCtx, delivery); err != nil {
		d.logger.Warn("delivery receipt could not be stored", "channel", channel.Name, "error", err)
	}
}

// ErrPermanent marks a failure that retrying cannot fix. A sender wraps its
// own errors with it when the remote side said the credential or destination is
// wrong, so three attempts are not spent proving it again.
var ErrPermanent = errors.New("notify: permanent failure")
