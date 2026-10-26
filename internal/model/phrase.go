package model

import "time"

// Phrase is a sentence the analysis wrote, as a catalogue key and the values
// that go into it, so the console can say it in the reader's language.
//
// Every sentence the engine writes stays in its English field as well: that is
// the API's default, what a webhook or a script reads, and what the tests
// assert. The phrase beside it is for the console, which owns the three
// catalogues — keeping Uzbek and Russian there, next to the rest of the
// console's words, is what keeps "connection pool" one term across the screen
// and the diagnosis instead of two translations that drift apart.
//
// Argument values are typed by what they hold, and the console formats each
// one in the reader's conventions:
//   - a number named `*_ns` is a duration, `*_ratio` a 0..1 share, `*_x` a
//     multiplier; any other number is a count;
//   - a time.Time is a moment, shown on the reader's own clock — which is
//     what "when did it start" has to mean, not UTC;
//   - a string starting with "@" is itself a catalogue key (an event type, a
//     measure name), and a *Phrase is a sentence inside a sentence;
//   - any other string is a name — a service, an endpoint, a statement — and
//     is never translated.
//
// The keys live under `say.` in the catalogues; a test in this package fails
// when Go uses a key one of the three catalogues lacks.
type Phrase struct {
	Key  string         `json:"key"`
	Args map[string]any `json:"args,omitempty"`
}

// Say builds a phrase from a key and alternating name/value pairs.
func Say(key string, pairs ...any) *Phrase {
	p := &Phrase{Key: key}
	if len(pairs) > 0 {
		p.Args = make(map[string]any, len(pairs)/2)
		for i := 0; i+1 < len(pairs); i += 2 {
			name, _ := pairs[i].(string)
			value := pairs[i+1]
			if t, ok := value.(time.Time); ok {
				value = t.UTC()
			}
			p.Args[name] = value
		}
	}
	return p
}

// Term is a catalogue reference for an argument: Term("say.event.timeout")
// is rendered as that key's text rather than as the literal string.
func Term(key string) string { return "@" + key }
