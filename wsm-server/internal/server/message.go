package server

import "time"

type Envelope struct {
	Type          string                 `json:"type"`
	RequestID     string                 `json:"request_id,omitempty"`
	CorrelationID string                 `json:"correlation_id,omitempty"`
	ConnectionID  string                 `json:"connection_id,omitempty"`
	Target        *Target                `json:"target,omitempty"`
	Broadcast     bool                   `json:"broadcast,omitempty"`
	Payload       map[string]interface{} `json:"payload,omitempty"`
	Timestamp     time.Time              `json:"timestamp,omitempty"`
}

type Target struct {
	EquipmentID   string   `json:"equipment_id,omitempty"`
	EquipmentIDs  []string `json:"equipment_ids,omitempty"`
	ConnectionIDs []string `json:"connection_ids,omitempty"`
	ReaderIDs     []string `json:"reader_ids,omitempty"`
	Mode          string   `json:"mode,omitempty"`
	ConnectionID  string   `json:"connection_id,omitempty"`
	ClientType    string   `json:"client_type,omitempty"`
	ReaderID      string   `json:"reader_id,omitempty"`
	Topic         string   `json:"topic,omitempty"`
}

type HelloPayload struct {
	DisplayName   string `json:"display_name,omitempty"`
	EquipmentType string `json:"equipment_type,omitempty"`
	EquipmentName string `json:"equipment_name,omitempty"`
	EquipmentID   string `json:"equipment_id,omitempty"`
	ClientType    string `json:"client_type"`
	ClientID      string `json:"client_id"`
	UserID        string `json:"user_id"`
	ReaderID      string `json:"reader_id"`
	Label         string `json:"label"`
}
