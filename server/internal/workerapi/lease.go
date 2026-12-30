// Package workerapi defines data shared by the versioned worker API and its clients.
package workerapi

import "time"

// Lease is the response allowlist. Text fields are data supplied by the
// customer or operator and must not be used to route or execute work.
type Lease struct {
	Item          string    `json:"item"`
	Class         string    `json:"class"`
	Fence         int64     `json:"fence"`
	Event         int64     `json:"event"`
	Expires       time.Time `json:"expires"`
	TurnEnds      time.Time `json:"turnEnds"`
	Repository    string    `json:"repository"`
	Language      string    `json:"language"`
	CustomerTitle string    `json:"customerTitle"`
	CustomerBrief string    `json:"customerBrief"`
	Scope         string    `json:"scope"`
	Deliverables  string    `json:"deliverables"`
	TaskKind      string    `json:"taskKind"`
	Task          string    `json:"task"`
	Instruction   string    `json:"instruction"`
	Notes         []string  `json:"notes"`
}

// Materials is what the customer sent for the website order that the worker holds.
// Every text is data supplied by the customer.
type Materials struct {
	Business string            `json:"business"`
	Services string            `json:"services"`
	Contact  string            `json:"contact"`
	Other    string            `json:"other"`
	Complete bool              `json:"complete"` // the customer said that this is everything
	Pictures []MaterialPicture `json:"pictures"`
}

// MaterialPicture names one picture to fetch. The logo has no description.
type MaterialPicture struct {
	Picture     string `json:"picture"`
	Description string `json:"description"`
}

// PictureFile is one picture. JSON carries its bytes as base64.
type PictureFile struct {
	Type string `json:"type"`
	Data []byte `json:"data"`
}
