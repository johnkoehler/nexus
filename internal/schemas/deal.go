package schemas

import (
	"fmt"
	"time"
)

const DealSchemaV1 = "deal.v1"

// Deal stages are normalized; connectors map their own labels to these.
const (
	StageProspecting = "prospecting"
	StageQualifying  = "qualifying"
	StageProposal    = "proposal"
	StageNegotiation = "negotiation"
	StageWon         = "won"
	StageLost        = "lost"
)

// Deal is the canonical representation of a sales opportunity. It links to
// its contact by that contact's ID in the *same source system*; there is no
// Account object.
type Deal struct {
	Schema string

	SourceSystem string
	ExternalID   string

	Title string
	Value float64
	Stage string // one of the Stage* constants
	Owner string

	// ContactExternalID is the owning contact's ID in SourceSystem. The
	// workflow guarantees that contact is synced before the deal.
	ContactExternalID string

	// ExpectedCloseDate is a calendar date (midnight UTC); zero if unset.
	ExpectedCloseDate time.Time

	SourceUpdatedAt time.Time
}

func (d Deal) Validate() error {
	switch {
	case d.SourceSystem == "":
		return fmt.Errorf("deal: source system is required")
	case d.ExternalID == "":
		return fmt.Errorf("deal: external id is required")
	case d.Title == "":
		return fmt.Errorf("deal: title is required")
	case d.ContactExternalID == "":
		return fmt.Errorf("deal: contact is required")
	case d.Value < 0:
		return fmt.Errorf("deal: value must be >= 0")
	case d.SourceUpdatedAt.IsZero():
		return fmt.Errorf("deal: source updated at is required")
	}
	switch d.Stage {
	case StageProspecting, StageQualifying, StageProposal, StageNegotiation, StageWon, StageLost:
	default:
		return fmt.Errorf("deal: unknown stage %q", d.Stage)
	}
	return nil
}

// Fingerprint is the copy of d hashed for idempotency (no timestamp).
func (d Deal) Fingerprint() Deal {
	d.SourceUpdatedAt = time.Time{}
	return d
}
