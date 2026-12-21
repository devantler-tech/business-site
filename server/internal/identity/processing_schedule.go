package identity

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
)

const processingScheduleLimit = 2000

type processingSchedule struct {
	English string
	Danish  string
}

func normalizeProcessingSchedule(english, danish string) processingSchedule {
	lines := strings.NewReplacer("\r\n", "\n", "\r", "\n")
	return processingSchedule{
		English: strings.TrimSpace(lines.Replace(english)),
		Danish:  strings.TrimSpace(lines.Replace(danish)),
	}
}

// complete is the contract every saved, shared, accepted and confirmed schedule
// is verified against: both languages fit the limits. It never gains an
// authoring rule, or evidence that verified when it was made would stop
// verifying.
func (s processingSchedule) complete() bool {
	return validRequestText(s.English, processingScheduleLimit, true) && validRequestText(s.Danish, processingScheduleLimit, true)
}

// unfilledScheduleMarks are what an unfinished schedule still holds (#912). The
// templates in processing-schedules/ put every field to fill in or delete in
// braces, and the optional fields carry an instruction inside their braces. An
// operator who deletes only the braces leaves that instruction behind.
var unfilledScheduleMarks = []string{"{", "}", "Delete if none", "Delete if no form", "Slet, hvis ingen"}

// filled is the authoring check for a new offer version only: neither language
// holds a template brace or instruction. Readers of stored evidence never call it.
func (s processingSchedule) filled() bool {
	for _, mark := range unfilledScheduleMarks {
		if strings.Contains(s.English, mark) || strings.Contains(s.Danish, mark) {
			return false
		}
	}
	return true
}

func (s processingSchedule) forLanguage(lang string) string {
	if lang == "da" {
		return s.Danish
	}
	return s.English
}

// bind keeps old proposal hashes intact and binds a completed hosted schedule
// to the same immutable proposal reviewed by the customer.
func (s processingSchedule) bind(digest string) (string, error) {
	if s == (processingSchedule{}) {
		return digest, nil
	}
	encoded, err := json.Marshal(s)
	if err != nil {
		return "", errTriageStorage
	}
	sum := sha256.Sum256(append([]byte("portal-processing-schedule-v1:"+digest+":"), encoded...))
	return hex.EncodeToString(sum[:]), nil
}
