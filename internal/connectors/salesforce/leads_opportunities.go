package salesforce

// RawLead is the subset of Salesforce's Lead object Nexus writes.
// Status values are Salesforce picklist labels.
type RawLead struct {
	FirstName  string `json:"FirstName"`
	LastName   string `json:"LastName"`
	Email      string `json:"Email"`
	Company    string `json:"Company"`
	LeadSource string `json:"LeadSource"`
	Status     string `json:"Status"`

	// NexusExternalID is the upsert key (source system's record ID).
	NexusExternalID string `json:"Nexus_External_Id__c,omitempty"`
}

// RawOpportunity is the subset of Salesforce's Opportunity object Nexus
// writes. CloseDate is "YYYY-MM-DD". The owning contact is referenced by
// its source-system ID in a custom text field rather than a lookup, so
// Salesforce doesn't need the contact's Salesforce Id to accept the write.
type RawOpportunity struct {
	Name      string  `json:"Name"`
	Amount    float64 `json:"Amount"`
	StageName string  `json:"StageName"`
	CloseDate string  `json:"CloseDate,omitempty"`

	NexusContactExternalID string `json:"Nexus_Contact_External_Id__c"`
	NexusExternalID        string `json:"Nexus_External_Id__c,omitempty"`
}
