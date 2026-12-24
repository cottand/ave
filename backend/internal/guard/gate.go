package guard

import (
	"context"
	"encoding/gob"
	"fmt"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
)

// Call is a tool call to be checked.
type Call struct {
	CallID    string
	Tool      string
	Arguments string
}

// Verdict is how a call was decided. When Pending is set the call waits for
// the user on approval ApprovalID.
type Verdict struct {
	Allow      bool
	Pending    bool
	ApprovalID string
	By         string
	Reason     string
}

// Approver decides calls. It records every decision, so the UI can show who
// allowed a call and why.
type Approver interface {
	Check(ctx context.Context, call Call) (Verdict, error)
}

// Decision is the user's answer to a pending approval, passed when resuming.
type Decision struct {
	Allow  bool
	Reason string
}

// Interrupt is the info attached to a run paused for an approval.
type Interrupt struct {
	ApprovalID string
}

func init() {
	gob.Register(Interrupt{})
}

// Gate wraps a tool so each call is checked by the approver first. A call
// needing the user pauses the run with an Eino interrupt; resuming with a
// Decision for it either runs the tool or tells the model it was denied.
func Gate(t tool.InvokableTool, approver Approver) tool.InvokableTool {
	return &gate{tool: t, approver: approver}
}

type gate struct {
	tool     tool.InvokableTool
	approver Approver
}

func (g *gate) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return g.tool.Info(ctx)
}

func (g *gate) InvokableRun(ctx context.Context, args string, opts ...tool.Option) (string, error) {
	if interrupted, _, approvalID := compose.GetInterruptState[string](ctx); interrupted {
		resumed, hasDecision, d := compose.GetResumeContext[Decision](ctx)
		if !resumed || !hasDecision {
			// Another call is being resumed; keep waiting.
			return "", tool.StatefulInterrupt(ctx, Interrupt{ApprovalID: approvalID}, approvalID)
		}
		if !d.Allow {
			return denied(d.Reason), nil
		}
		return g.tool.InvokableRun(ctx, args, opts...)
	}

	info, err := g.tool.Info(ctx)
	if err != nil {
		return "", err
	}
	v, err := g.approver.Check(ctx, Call{CallID: compose.GetToolCallID(ctx), Tool: info.Name, Arguments: args})
	if err != nil {
		return "", fmt.Errorf("checking tool call: %w", err)
	}
	switch {
	case v.Pending:
		return "", tool.StatefulInterrupt(ctx, Interrupt{ApprovalID: v.ApprovalID}, v.ApprovalID)
	case v.Allow:
		return g.tool.InvokableRun(ctx, args, opts...)
	default:
		return denied(v.Reason), nil
	}
}

func denied(reason string) string {
	if reason == "" {
		return "denied by the user"
	}
	return "denied by the user: " + reason
}
