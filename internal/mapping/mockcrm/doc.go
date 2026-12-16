// Package mockcrm maps between Mock CRM payloads and the canonical schemas.
// Mappers are pure and deterministic; API calls and state updates stay in
// connectors and workflows. Naming is relative to the canonical schema: To*
// turns a Mock CRM record into one, From* turns one into what Mock CRM accepts.
package mockcrm
