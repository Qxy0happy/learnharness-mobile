package agent

import (
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/msgs"
)

// NewMessageID mints a desktop-shaped message id: msg_<base36 millis>_<8 hex>.
func NewMessageID(now time.Time) string {
	return msgs.MessageID(now, "")
}
