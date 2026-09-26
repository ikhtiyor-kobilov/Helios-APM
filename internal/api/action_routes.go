package api

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/helios-io/helios/internal/action"
	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/incident"
	"github.com/helios-io/helios/internal/playbook"
)

// Approved actions: a playbook step handed to the operator's own automation.
//
// The request names a step by its place in a playbook this incident's
// investigation produced, never by its text. The server looks the step up
// itself, so what reaches the runbook endpoint is always something HELIOS
// recommended for this incident — a client cannot turn the endpoint into a
// remote shell by posting a command of its own.

type actionRequest struct {
	PlaybookID string `json:"playbook_id"`
	// Step is a remediation step's order; Command a generated command's
	// label. Exactly one is set.
	Step    int    `json:"step,omitempty"`
	Command string `json:"command,omitempty"`
	Note    string `json:"note,omitempty"`
}

type actionResponse struct {
	ID       string        `json:"id"`
	Accepted bool          `json:"accepted"`
	Result   action.Result `json:"result"`
}

// maxActionNote bounds the free text that travels with an action.
const maxActionNote = 500

func (s *Server) actionRoutes(mux *http.ServeMux) {
	if !s.actions.Enabled() || s.incidents == nil || s.investigations == nil {
		return
	}
	s.route(mux, http.MethodPost, "/api/v1/incidents/{id}/actions", auth.PermIncidentsWrite, s.handleIncidentAction)
}

func (s *Server) handleIncidentAction(w http.ResponseWriter, r *http.Request) error {
	one, stored, err := s.visibleInvestigation(r)
	if err != nil {
		return err
	}
	var req actionRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}
	if (req.Step == 0) == (req.Command == "") {
		return badRequest("name either a remediation step or a command, not both and not neither")
	}
	note := strings.TrimSpace(req.Note)
	if len(note) > maxActionNote {
		return badRequest("the note is longer than %d characters", maxActionNote)
	}

	var book *playbook.Playbook
	for i := range stored.Playbooks {
		if stored.Playbooks[i].ID == req.PlaybookID {
			book = &stored.Playbooks[i]
			break
		}
	}
	if book == nil {
		return notFound("playbook %q was not recommended for incident %d", req.PlaybookID, one.ID)
	}

	out := action.Request{
		ID:            newActionID(),
		IncidentID:    one.ID,
		Incident:      one.Title,
		Service:       one.Service,
		PlaybookID:    book.ID,
		PlaybookTitle: book.Title,
		Note:          note,
		RequestedBy:   principal(r).Label(),
		RequestedAt:   s.now(),
	}
	var what string
	if req.Step != 0 {
		for _, step := range book.Remediation {
			if step.Order == req.Step {
				out.Kind = "step"
				out.Step = &action.Step{Order: step.Order, Action: step.Action, Why: step.Why}
				what = step.Action
			}
		}
		if out.Step == nil {
			return notFound("playbook %q has no remediation step %d", book.ID, req.Step)
		}
	} else {
		for _, cmd := range book.Commands {
			if cmd.Label == req.Command {
				// The package drops destructive commands before they are
				// stored; this is the second lock on the same door.
				if cmd.Safety == playbook.SafetyDestructive {
					return badRequest("a destructive command is never sent")
				}
				out.Kind = "command"
				out.Command = &action.Command{Label: cmd.Label, Platform: cmd.Platform, Command: cmd.Command, Safety: cmd.Safety}
				what = cmd.Label + ": " + cmd.Command
			}
		}
		if out.Command == nil {
			return notFound("playbook %q has no command %q", book.ID, req.Command)
		}
	}

	result, sendErr := s.actions.Send(r.Context(), out)

	// Whatever happened goes on the timeline, the refusal and the silence
	// included: "somebody pressed restart and nothing answered" is part of
	// the incident's story.
	var outcome string
	switch {
	case sendErr != nil:
		outcome = "the runbook endpoint did not answer"
	case result.Accepted():
		outcome = "the runbook endpoint accepted it (" + strconv.Itoa(result.Status) + ")"
		if result.Body != "" {
			outcome += ": " + result.Body
		}
	default:
		outcome = "the runbook endpoint refused it (" + strconv.Itoa(result.Status) + ")"
	}
	text := fmt.Sprintf("Action requested — %s. %s.", what, outcome)
	if note != "" {
		text += " Note: " + note
	}
	if event, err := incident.CommentEvent(text, out.RequestedBy, s.now()); err == nil {
		if _, err := s.incidents.AppendEvent(r.Context(), one.ID, event); err != nil {
			s.logger.Warn("could not record an action on the timeline", "incident", one.ID, "error", err)
		}
	}

	if sendErr != nil {
		return &httpError{status: http.StatusBadGateway, code: "action_unreachable", message: sendErr.Error()}
	}
	writeJSON(w, http.StatusOK, actionResponse{ID: out.ID, Accepted: result.Accepted(), Result: result})
	return nil
}

func newActionID() string {
	buf := make([]byte, 8)
	_, _ = rand.Read(buf)
	return "act_" + hex.EncodeToString(buf)
}
