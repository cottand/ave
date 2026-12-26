package turns

import (
	"errors"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/cottand/ave/internal/agent/tools"
	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/guard"
	"github.com/cottand/ave/internal/push"
)

// notifications records what the fixture's runner notifies.
func (f *fixture) notifications() *[]push.Notification {
	var got []push.Notification
	f.runner.opts.Notify = func(chatID string, n push.Notification) {
		if chatID == f.chat.ID {
			got = append(got, n)
		}
	}
	return &got
}

func TestNotifiesReply(t *testing.T) {
	f := setup(t, echo)
	got := f.notifications()
	f.start(t)
	f.send(t, "hello")
	f.runner.Wait()
	if len(*got) != 1 || (*got)[0] != (push.Notification{Title: "Bot", Body: "re: hello"}) {
		t.Fatalf("notifications = %+v", *got)
	}
}

func TestNotifiesFailure(t *testing.T) {
	f := setup(t, func(int, []*schema.AgenticMessage) (*schema.AgenticMessage, error) {
		return nil, errors.New("overloaded")
	})
	got := f.notifications()
	f.start(t)
	f.send(t, "hello")
	f.runner.Wait()
	if len(*got) != 1 || (*got)[0].Title != "Bot couldn't reply" {
		t.Fatalf("notifications = %+v", *got)
	}
}

func TestNotifiesApproval(t *testing.T) {
	f := approvalSetup(t, guard.ModeAsk)
	got := f.notifications()
	f.start(t)
	f.send(t, "run it")
	f.runner.Wait()
	want := push.Notification{Title: "Bot needs your approval", Body: "It wants to use shell"}
	if len(*got) != 1 || (*got)[0] != want {
		t.Fatalf("notifications = %+v", *got)
	}
}

func TestAnsweredApprovalDoesNotNotify(t *testing.T) {
	f := approvalSetup(t, guard.ModeAsk)
	got := f.notifications()
	f.runner.notifyApproval(t.Context(), f.chat.ID, domain.Bot{Name: "Bot"})
	if len(*got) != 0 {
		t.Fatalf("notifications = %+v", *got)
	}
}

func TestNotifiesQuestion(t *testing.T) {
	f := toolSetup(t, callThenEcho(tools.AskUserName, `{"question":"Which colour?","choices":["red","blue"]}`))
	got := f.notifications()
	f.start(t)
	f.send(t, "paint it")
	f.runner.Wait()
	want := push.Notification{Title: "Bot has a question", Body: "Which colour?"}
	if len(*got) != 1 || (*got)[0] != want {
		t.Fatalf("notifications = %+v", *got)
	}
}
