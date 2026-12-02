package customeridentity

import "time"

// DeletionTarget identifies one provider account by its original creation time.
type DeletionTarget struct {
	UserID       string
	Organization string
	CreatedAt    time.Time
}
