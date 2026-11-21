package notification

import (
	"github.com/idekube-project/idekube-platform/backend/core/notice"
)

// The kinds of notification that are this module's own, which bring their
// own words: what administrators announce, and the message one sends to try
// the mail server, which is not among the preferences. Every other kind is
// declared by the module whose events it is about.
const (
	announcement = "announcement"
	test         = "test"
)

// preferred are the kinds people choose about, with whether each is
// emailed unless they say otherwise.
func (n *Notifications) preferred() []notice.Kind {
	return append([]notice.Kind{{Name: announcement, Email: true}}, n.d.Notices.Kinds()...)
}
