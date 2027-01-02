package identity

import (
	"log"
	"net/http"
)

const (
	repositoryWebhookPath = "/portal/github/webhook"
	// repositoryWebhookLimit is far below what GitHub may send, because anybody can send a
	// body here and it must be read before its signature can be checked. A larger message is
	// refused; reading a repository still asks GitHub first, so access ends there as well.
	repositoryWebhookLimit = 1 << 20
)

// repositoryWebhook ends connections when GitHub says that access has ended. It works whenever
// the App is set up, also while the page is switched off: access that a customer takes away on
// GitHub must end here too.
func (b *browser) repositoryWebhook(w http.ResponseWriter, r *http.Request) {
	s := b.foundation
	if r.Method != http.MethodPost || s.repositories == nil {
		http.NotFound(w, r)
		return
	}
	message, err := s.repositories.Message(http.MaxBytesReader(w, r.Body, repositoryWebhookLimit), r.Header)
	if err != nil {
		http.Error(w, "Invalid message", http.StatusBadRequest)
		return
	}
	if err := s.endRepositoryAccess(r.Context(), message); err != nil {
		// GitHub shows the message as failed, and it can be sent again from there.
		log.Print("portal: a message from GitHub was not processed")
		http.Error(w, "Message not processed", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
