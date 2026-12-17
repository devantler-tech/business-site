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

// filled is the authoring check for a new offer version only. The templates in
// processing-schedules/ mark every field to fill in or delete in braces, so a
// brace means the operator has not finished (#912). Readers of stored evidence
// never call it.
func (s processingSchedule) filled() bool {
	return !strings.ContainsAny(s.English, "{}") && !strings.ContainsAny(s.Danish, "{}")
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
