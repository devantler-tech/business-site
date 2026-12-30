package identity

import (
	"io"
	"net/http"
	"strings"

	"github.com/devantler-tech/business-site/server/internal/picture"
)

// websiteUploadLimits are the largest files a customer can send with their website
// materials. The page makes a photo smaller before it sends it.
var websiteUploadLimits = map[string]int64{
	"logo":  2 * 1024 * 1024,
	"photo": 4 * 1024 * 1024,
}

// websiteMaterialsFile names the file that a form at the path after /portal/requests/
// sends, or is empty when it sends none.
func websiteMaterialsFile(path string) string {
	if id, found := strings.CutSuffix(path, "/materials/logo"); found && opaqueRequestID.MatchString(id) {
		return "logo"
	}
	id, photo, found := strings.Cut(path, "/materials/photos")
	if !found || !opaqueRequestID.MatchString(id) {
		return ""
	}
	if photo, one := strings.CutPrefix(photo, "/"); photo != "" && (!one || !opaqueRequestID.MatchString(photo)) {
		return ""
	}
	return "photo"
}

// websiteUpload reads the one file of an upload form.
func websiteUpload(r *http.Request, name string) ([]byte, error) {
	if r.MultipartForm == nil {
		return nil, picture.ErrUnknown
	}
	files, limit := r.MultipartForm.File[name], websiteUploadLimits[name]
	if len(r.MultipartForm.File) != 1 || len(files) != 1 {
		return nil, picture.ErrUnknown
	}
	if files[0].Size > limit {
		return nil, picture.ErrLarge
	}
	file, err := files[0].Open()
	if err != nil {
		return nil, picture.ErrUnknown
	}
	defer func() { _ = file.Close() }()
	input, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, picture.ErrUnknown
	}
	if int64(len(input)) > limit {
		return nil, picture.ErrLarge
	}
	return input, nil
}

// An oversized body cannot be parsed for its CSRF token. Return only public
// format guidance, in the language selected in the form's action.
func writeWebsiteUploadTooLarge(w http.ResponseWriter, r *http.Request, name string) {
	// cspell:words foto vælg
	message := map[string]string{
		"logo en":  "Choose a PNG or JPEG logo smaller than 2 MB.",
		"logo da":  "Vælg et logo i PNG eller JPEG på under 2 MB.",
		"photo en": "Choose a JPEG or PNG photo smaller than 4 MB.",
		"photo da": "Vælg et foto i JPEG eller PNG på under 4 MB.",
	}[name+" "+language(r)]
	http.Error(w, message, http.StatusRequestEntityTooLarge)
}
