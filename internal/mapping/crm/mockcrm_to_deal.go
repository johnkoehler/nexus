package crm

import (
	"fmt"
	"time"

	"nexus/internal/connectors/mockcrm"
	"nexus/internal/schemas/crm"
)

var mockDealStage = map[string]string{
	"Lead In":       crm.StageProspecting,
	"Contact Made":  crm.StageQualifying,
	"Proposal Sent": crm.StageProposal,
	"Negotiation":   crm.StageNegotiation,
	"Won":           crm.StageWon,
	"Lost":          crm.StageLost,
}

// FromMockCRMDeal maps a raw Mock CRM Deal into the canonical schema. Mock
// CRM deals reference their contact directly (no Account object).
func FromMockCRMDeal(raw mockcrm.RawDeal) (crm.Deal, error) {
	stage, ok := mockDealStage[raw.Stage]
	if !ok {
		return crm.Deal{}, fmt.Errorf("map mockcrm deal %s: unknown stage %q", raw.ID, raw.Stage)
	}
	updatedAt, err := parseTime("updatedAt", raw.UpdatedAt)
	if err != nil {
		return crm.Deal{}, fmt.Errorf("map mockcrm deal %s: %w", raw.ID, err)
	}
	var closeDate time.Time
	if raw.ExpectedCloseDate != "" {
		closeDate, err = time.Parse("2006-01-02", raw.ExpectedCloseDate)
		if err != nil {
			return crm.Deal{}, fmt.Errorf("map mockcrm deal %s: expectedCloseDate %q: %w", raw.ID, raw.ExpectedCloseDate, err)
		}
	}

	d := crm.Deal{
		Schema:            crm.DealSchemaV1,
		SourceSystem:      mockcrm.SourceSystem,
		ExternalID:        raw.ID,
		Title:             raw.Title,
		Value:             raw.Value,
		Stage:             stage,
		Owner:             raw.Owner,
		ContactExternalID: raw.ContactID,
		ExpectedCloseDate: closeDate,
		SourceUpdatedAt:   updatedAt,
	}
	if err := d.Validate(); err != nil {
		return crm.Deal{}, fmt.Errorf("map mockcrm deal %s: %w", raw.ID, err)
	}
	return d, nil
}

// MockCRMDealUpdatedAt returns raw's updatedAt, or zero if missing/malformed.
func MockCRMDealUpdatedAt(raw mockcrm.RawDeal) time.Time { return lenientTime(raw.UpdatedAt) }
