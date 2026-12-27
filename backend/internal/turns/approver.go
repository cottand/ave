package turns

import (
	"context"
	"errors"
	"time"

	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/guard"
	"github.com/cottand/ave/internal/id"
	"github.com/cottand/ave/internal/store"
)

// Approver is the guard.Approver for turns: it decides each call with the
// run's policy and records the decision, leaving calls that need the user
// pending.
type Approver struct {
	Store *store.Store
	// Classifier judges calls in auto mode; without one they all ask.
	Classifier *guard.Classifier
}

func (s *Approver) Check(ctx context.Context, call guard.Call) (guard.Verdict, error) {
	run, ok := guard.RunFrom(ctx)
	if !ok {
		return guard.Verdict{}, errors.New("guard: no run in context")
	}
	out := guard.Decide(ctx, run, call, s.Classifier)

	a := &domain.ToolApproval{
		ID:        id.New(domain.ApprovalIDName),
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
		return guard.Verdict{}, err
	}
	return guard.Verdict{Allow: out.Allow, Pending: !out.Allow, ApprovalID: a.ID, By: out.By, Reason: out.Reason}, nil
}

// toRules converts a chat's stored rules.
func toRules(rows []domain.ToolRule) []guard.Rule {
	rules := make([]guard.Rule, len(rows))
	for i, r := range rows {
		rules[i] = guard.Rule{Tool: r.Tool, Arguments: r.Arguments}
	}
	return rules
}
