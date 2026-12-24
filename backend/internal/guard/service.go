package guard

import (
	"context"
	"errors"
	"time"

	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/store"
)

// Service is the Approver for turns: it decides each call with the run's
// policy and records the decision, leaving calls that need the user pending.
type Service struct {
	Store *store.Store
	// Classifier judges calls in auto mode; without one they all ask.
	Classifier *Classifier
}

func (s *Service) Check(ctx context.Context, call Call) (Verdict, error) {
	run, ok := RunFrom(ctx)
	if !ok {
		return Verdict{}, errors.New("guard: no run in context")
	}
	out := Decide(ctx, run, call, s.Classifier)

	a := &domain.ToolApproval{
		ChatID:    run.ChatID,
		TurnID:    run.TurnID,
		CallID:    call.CallID,
		Tool:      call.Tool,
		Arguments: call.Arguments,
		Status:    domain.ApprovalPending,
		DecidedBy: out.By,
		Reason:    out.Reason,
	}
	if out.Allow {
		now := time.Now().UTC()
		a.Status, a.DecidedAt = domain.ApprovalAllowed, &now
	}
	if err := s.Store.CreateApproval(context.WithoutCancel(ctx), a); err != nil {
		return Verdict{}, err
	}
	return Verdict{Allow: out.Allow, Pending: !out.Allow, ApprovalID: a.ID, By: out.By, Reason: out.Reason}, nil
}

// Rules converts a chat's stored rules.
func Rules(rows []domain.ToolRule) []Rule {
	rules := make([]Rule, len(rows))
	for i, r := range rows {
		rules[i] = Rule{Tool: r.Tool, Arguments: r.Arguments}
	}
	return rules
}
