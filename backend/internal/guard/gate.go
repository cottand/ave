package guard

import (
	"context"
	"encoding/gob"
	"fmt"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
	"github.com/cottand/ave/internal/domain"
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
type Decision = domain.Decision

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

// GateEnhanced is Gate for tools returning rich results, e.g. images.
func GateEnhanced(t tool.EnhancedInvokableTool, approver Approver) tool.EnhancedInvokableTool {
	return &enhancedGate{tool: t, approver: approver}
}

type gate struct {
	tool     tool.InvokableTool
	approver Approver
}

func (g *gate) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return g.tool.Info(ctx)
}

func (g *gate) InvokableRun(ctx context.Context, args string, opts ...tool.Option) (string, error) {
	run, deniedReason, err := admit(ctx, g.tool, g.approver, args)
	if err != nil || !run {
		return deniedReason, err
	}
	return g.tool.InvokableRun(ctx, args, opts...)
}

type enhancedGate struct {
	tool     tool.EnhancedInvokableTool
	approver Approver
}

func (g *enhancedGate) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return g.tool.Info(ctx)
}

func (g *enhancedGate) InvokableRun(ctx context.Context, arg *schema.ToolArgument, opts ...tool.Option) (*schema.ToolResult, error) {
	var args string
	if arg != nil {
		args = arg.Text
	}
	run, deniedReason, err := admit(ctx, g.tool, g.approver, args)
	if err != nil {
		return nil, err
	}
	if !run {
		return &schema.ToolResult{Parts: []schema.ToolOutputPart{{Type: schema.ToolPartTypeText, Text: deniedReason}}}, nil
	}
	return g.tool.InvokableRun(ctx, arg, opts...)
}

// admit decides whether a call may run. When it may not, deniedReason is the
// result to give the model; an interrupt error pauses the run for the user.
func admit(ctx context.Context, t tool.BaseTool, approver Approver, args string) (run bool, deniedReason string, err error) {
	if interrupted, _, approvalID := compose.GetInterruptState[string](ctx); interrupted {
		resumed, hasDecision, d := compose.GetResumeContext[Decision](ctx)
		if !resumed || !hasDecision {
			// Another call is being resumed; keep waiting.
			return false, "", tool.StatefulInterrupt(ctx, Interrupt{ApprovalID: approvalID}, approvalID)
		}
		if !d.Allow {
			return false, denied(d.Reason), nil
		}
		return true, "", nil
	}

	info, err := t.Info(ctx)
	if err != nil {
		return false, "", err
	}
	v, err := approver.Check(ctx, Call{CallID: compose.GetToolCallID(ctx), Tool: info.Name, Arguments: args})
	if err != nil {
		return false, "", fmt.Errorf("checking tool call: %w", err)
	}
	switch {
	case v.Pending:
		return false, "", tool.StatefulInterrupt(ctx, Interrupt{ApprovalID: v.ApprovalID}, v.ApprovalID)
	case v.Allow:
		return true, "", nil
	default:
		return false, denied(v.Reason), nil
	}
}

func denied(reason string) string {
	if reason == "" {
		return "denied by the user"
	}
	return "denied by the user: " + reason
}
