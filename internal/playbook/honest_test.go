package playbook

import (
	"testing"

	"github.com/helios-io/helios/internal/model"
)

func find(books []Playbook, id string) (Playbook, bool) {
	for _, book := range books {
		if book.ID == id {
			return book, true
		}
	}
	return Playbook{}, false
}

// One fact alone is 1 of 1, and printing that as complete confidence reads as
// far more than was seen.
func TestOneMeasuredConditionIsNotFullConfidence(t *testing.T) {
	book, ok := find(Match(Signals{Memory: 0.9}), MemoryPressure)
	if !ok {
		t.Fatal("memory pressure was not offered")
	}
	if book.Confidence != 0.5 {
		t.Errorf("confidence = %v, want 0.5 from a single condition", book.Confidence)
	}
	if book.Checked != 1 || len(book.Matched) != 1 {
		t.Errorf("matched %d of %d, want 1 of 1", len(book.Matched), book.Checked)
	}
}

// fix.md 12: a broker refusing a login is not a consumer falling behind, and
// scaling the consumers fixes nothing.
func TestBrokerFailureIsNotQueueLag(t *testing.T) {
	books := Match(Signals{
		ConnectionType: "messaging", MessagingSystem: "kafka", Dependency: "kafka",
		EventCounts: map[model.EventType]int{model.EventDependencyFailure: 5},
	})
	if _, ok := find(books, QueueLag); ok {
		t.Error("a broker failure with no lag measured was offered as lag")
	}
	if _, ok := find(books, ConnectionRefused); ok {
		t.Error("a broker failure was offered the generic refused-connection advice")
	}
	if _, ok := find(books, BrokerFailure); !ok {
		t.Errorf("the broker rule did not match: %v", books)
	}
}

// fix.md 14: 60 messages are not a minute.
func TestMessagesAreNotSeconds(t *testing.T) {
	book, ok := find(Match(Signals{QueueLagMessages: 60}), QueueLag)
	if !ok {
		t.Fatal("measured lag was not offered")
	}
	for _, why := range book.Matched {
		if why == "lag has passed a minute" {
			t.Fatal("a count of messages was read as a duration")
		}
	}
}

// fix.md 5: a service slow for any other reason says nothing about its database
// or its cache, and a cache answering with errors has none of a slow cache's fixes.
func TestLatencyElsewhereIsNotEvidenceAgainstADependency(t *testing.T) {
	books := Match(Signals{
		ConnectionType: "db", LatencyRatio: 9,
		EventCounts: map[model.EventType]int{model.EventCacheFailure: 3},
	})
	if _, ok := find(books, SlowQuery); ok {
		t.Error("slow query was offered with no slow call measured on the database")
	}
	if _, ok := find(books, CacheLatency); ok {
		t.Error("cache degradation was offered with no slow call measured on the cache")
	}
	if _, ok := find(books, CacheErrors); !ok {
		t.Error("failing cache calls did not get the cache error rule")
	}
}

// fix.md 3: a statement repeated within a request is a loop, and backing off
// is the wrong fix for it.
func TestRepeatedStatementIsNotARetryStorm(t *testing.T) {
	books := Match(Signals{
		RetryRatio: 80, AmplifiedStatement: "select name from products",
		EventCounts: map[model.EventType]int{model.EventDependencyFailure: 3},
	})
	if _, ok := find(books, RetryStorm); ok {
		t.Error("an N+1 was offered as a retry storm")
	}
	if _, ok := find(books, QueryAmplification); !ok {
		t.Error("the N+1 rule did not match")
	}
}

// fix.md, finding D: a statement timeout does nothing to an idle transaction.
func TestPoolAdviceNamesTheIdleTransactionLimit(t *testing.T) {
	book, ok := find(Match(Signals{
		EventCounts: map[model.EventType]int{model.EventPoolExhaustion: 3},
	}), DBPoolExhaustion)
	if !ok {
		t.Fatal("pool exhaustion was not offered")
	}
	for _, step := range book.Remediation {
		if step.Order == 1 && step.Action != "Close the connection on every way out of the code that opened it, including when it throws" {
			t.Errorf("first step = %q, want closing the leak", step.Action)
		}
	}
	last := book.Remediation[len(book.Remediation)-1]
	if last.Why == "" {
		t.Error("the idle transaction limit does not say why a statement timeout will not do")
	}
}
