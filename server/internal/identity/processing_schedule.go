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

func (s processingSchedule) complete() bool {
	return validRequestText(s.English, processingScheduleLimit, true) && validRequestText(s.Danish, processingScheduleLimit, true)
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
