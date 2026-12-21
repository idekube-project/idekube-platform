package notification

// EmailStatus is the explicit delivery state of an inbox row's email channel.
type EmailStatus string

const (
	EmailNone    EmailStatus = "none"
	EmailPending EmailStatus = "pending"
	EmailSent    EmailStatus = "sent"
	EmailFailed  EmailStatus = "failed"
)

// AnnouncementStatus is the explicit fan-out lifecycle state of an announcement.
type AnnouncementStatus string

const (
	AnnouncementPending    AnnouncementStatus = "pending"
	AnnouncementDelivering AnnouncementStatus = "delivering"
	AnnouncementSent       AnnouncementStatus = "sent"
)
