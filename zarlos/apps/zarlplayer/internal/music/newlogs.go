package music

import "time"

// LogEntry is a structured, locally retained diagnostic. Messages are controlled
// categories, never provider error text, identifiers or SDK output.
type LogEntry struct {
	Sequence   uint64    `json:"sequence"`
	Time       time.Time `json:"time"`
	Level      string    `json:"level"`
	Component  string    `json:"component"`
	Operation  string    `json:"operation"`
	Message    string    `json:"message"`
	HTTPStatus int       `json:"httpStatus,omitempty"`
	RetryAt    time.Time `json:"retryAt,omitempty"`
	Layer      Layer     `json:"layer,omitempty"`
	Cached     bool      `json:"cached,omitempty"`
}

type LogDetails struct {
	Entries []LogEntry `json:"entries"`
	Dropped uint64     `json:"dropped"`
}

func (LogDetails) entity() {}
