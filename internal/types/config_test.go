package types

import "testing"

func TestMatches(t *testing.T) {
	b := Binding{Control: "dial", Index: 2, Event: "turn", Action: Action{Kind: "command", Command: "true"}}
	if !b.Matches(Event{Control: "dial", Index: 2, Event: "turn"}) {
		t.Fatal("expected match")
	}
	if b.Matches(Event{Control: "dial", Index: 1, Event: "turn"}) {
		t.Fatal("unexpected match")
	}
}
