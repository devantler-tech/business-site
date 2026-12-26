package caldav

// cspell:words getetag multistatus propstat

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/devantler-tech/business-site/server/internal/booking"
)

const maxICloudResources = 2048

type iCloudSyncRequest struct {
	XMLName xml.Name `xml:"DAV: sync-collection"`
	Token   string   `xml:"DAV: sync-token"`
	Level   int      `xml:"DAV: sync-level"`
	Props   struct {
		ETag struct{} `xml:"DAV: getetag"`
	} `xml:"DAV: prop"`
}

type iCloudMultiStatus struct {
	XMLName   xml.Name            `xml:"DAV: multistatus"`
	Tokens    []string            `xml:"DAV: sync-token"`
	Responses []iCloudDAVResponse `xml:"DAV: response"`
	Errors    []struct{}          `xml:"DAV: error"`
}

type iCloudDAVResponse struct {
	Hrefs  []string        `xml:"DAV: href"`
	Status []string        `xml:"DAV: status"`
	Props  []iCloudDAVProp `xml:"DAV: propstat"`
	Errors []struct{}      `xml:"DAV: error"`
}

type iCloudDAVProp struct {
	Status []string                 `xml:"DAV: status"`
	Props  []iCloudCalendarResource `xml:"DAV: prop"`
	Errors []struct{}               `xml:"DAV: error"`
}

type iCloudCalendarResource struct {
	ETags []string `xml:"DAV: getetag"`
	Data  []string `xml:"urn:ietf:params:xml:ns:caldav calendar-data"`
}

func (c *Client) iCloudSync(ctx context.Context, client *http.Client, collection, token string) (iCloudMultiStatus, error) {
	report, err := c.iCloudReport(ctx, client, collection, "0", iCloudSyncRequest{Token: token, Level: 1})
	if err != nil {
		return iCloudMultiStatus{}, err
	}
	report.Responses = slices.DeleteFunc(report.Responses, func(row iCloudDAVResponse) bool {
		return c.describesCollection(row, collection)
	})
	return report, nil
}

// A provider may list the calendar itself beside its events. That row names no
// event, with or without a version. One that reports anything else, such as a
// truncated listing, is kept and refused.
func (c *Client) describesCollection(row iCloudDAVResponse, collection string) bool {
	if len(row.Hrefs) != 1 || len(row.Status) != 0 || len(row.Errors) != 0 || len(row.Props) == 0 {
		return false
	}
	for _, properties := range row.Props {
		if len(properties.Errors) != 0 || len(properties.Status) != 1 ||
			(!davStatus(properties.Status[0], "200") && !davStatus(properties.Status[0], "404")) {
			return false
		}
	}
	address, err := c.iCloudAddress(row.Hrefs[0])
	return err == nil && address.Path == collection
}

// A calendar listing uses only DAV metadata and an unfiltered sync token. A
// date-filtered query can omit an entire resource that has a moved occurrence.
func (c *Client) iCloudInventory(ctx context.Context, client *http.Client, collection string) (map[string]string, string, error) {
	listing, err := c.iCloudSync(ctx, client, collection, "")
	if err != nil {
		return nil, "", err
	}
	token, ok := listing.syncToken()
	if !ok || len(listing.Responses) == 0 {
		return nil, "", freeBusyListingInvalid
	}
	inventory := make(map[string]string, len(listing.Responses))
	for _, row := range listing.Responses {
		href, resource, err := c.iCloudResource(row, collection)
		if err != nil {
			return nil, "", err
		}
		if len(resource.Data) != 0 || inventory[href] != "" {
			return nil, "", freeBusyListingInvalid
		}
		inventory[href] = resource.ETags[0]
	}
	return inventory, token, nil
}

func (c *Client) iCloudReport(ctx context.Context, client *http.Client, collection, depth string, value any) (iCloudMultiStatus, error) {
	data, err := xml.Marshal(value)
	if err != nil {
		return iCloudMultiStatus{}, booking.ErrUnavailable
	}
	request, err := c.sourceRequest(ctx, "REPORT", collection, bytes.NewReader(data))
	if err != nil {
		return iCloudMultiStatus{}, err
	}
	request.Header.Set("Accept", "application/xml, text/xml")
	request.Header.Set("Content-Type", "application/xml; charset=utf-8")
	request.Header.Set("Depth", depth)

	response, err := client.Do(request)
	if err != nil {
		return iCloudMultiStatus{}, freeBusyConnectionFailure
	}
	defer func() { _ = response.Body.Close() }()
	switch response.StatusCode {
	case http.StatusMultiStatus:
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return iCloudMultiStatus{}, freeBusyAccessRefused
	case http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return iCloudMultiStatus{}, freeBusyReportUnsupported
	default:
		return iCloudMultiStatus{}, freeBusyReportRejected
	}
	media, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || (media != "application/xml" && media != "text/xml") || response.ContentLength > maxReportBytes {
		return iCloudMultiStatus{}, freeBusyResponseUnreadable
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxReportBytes+1))
	if err != nil || len(body) > maxReportBytes || ctx.Err() != nil {
		return iCloudMultiStatus{}, freeBusyResponseUnreadable
	}
	decoder := xml.NewDecoder(bytes.NewReader(body))
	var report iCloudMultiStatus
	if err := decoder.Decode(&report); err != nil || len(report.Errors) != 0 || len(report.Responses) > maxICloudResources {
		return iCloudMultiStatus{}, freeBusyResponseInvalid
	}
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return report, nil
		}
		space, ok := token.(xml.CharData)
		if err != nil || !ok || len(bytes.TrimSpace(space)) != 0 {
			return iCloudMultiStatus{}, freeBusyResponseInvalid
		}
	}
}

func (s iCloudMultiStatus) syncToken() (string, bool) {
	if len(s.Tokens) != 1 {
		return "", false
	}
	token := s.Tokens[0]
	if token == "" || len(token) > 2048 || strings.ContainsFunc(token, unicode.IsSpace) || strings.ContainsFunc(token, unicode.IsControl) {
		return "", false
	}
	return token, true
}

func (c *Client) iCloudResource(row iCloudDAVResponse, collection string) (string, iCloudCalendarResource, error) {
	if len(row.Hrefs) != 1 || len(row.Status) != 0 || len(row.Errors) != 0 || len(row.Props) != 1 {
		return "", iCloudCalendarResource{}, freeBusyEntryStatusInvalid
	}
	properties := row.Props[0]
	if len(properties.Status) != 1 || !davStatus(properties.Status[0], "200") || len(properties.Errors) != 0 || len(properties.Props) != 1 {
		return "", iCloudCalendarResource{}, freeBusyEntryStatusInvalid
	}
	resource := properties.Props[0]
	href, err := c.iCloudHref(row.Hrefs[0], collection)
	if err != nil {
		return "", iCloudCalendarResource{}, err
	}
	if len(resource.ETags) != 1 || !strongEventTag.MatchString(resource.ETags[0]) {
		return "", iCloudCalendarResource{}, freeBusyEntryVersionInvalid
	}
	return href, resource, nil
}

func davStatus(status, code string) bool {
	fields := strings.Fields(status)
	return len(fields) >= 2 && (fields[0] == "HTTP/1.1" || fields[0] == "HTTP/2") && fields[1] == code
}

func (c *Client) iCloudAddress(value string) (*url.URL, error) {
	address, err := url.Parse(value)
	if err != nil || len(value) > 4096 || address.User != nil || address.Opaque != "" || strings.ContainsAny(value, "?#\\") ||
		strings.Contains(strings.ToLower(value), "%2f") {
		return nil, freeBusyEntryAddressInvalid
	}
	if address.Host != "" || address.Scheme != "" {
		// iCloud can label a resource with its public root name even when
		// the request is pinned to a partition. Only its path goes back.
		host := strings.TrimSuffix(address.Host, ":443")
		if address.Scheme != "https" || (host != strings.TrimSuffix(c.origin.Host, ":443") && host != "caldav.icloud.com") {
			return nil, freeBusyEntryHostInvalid
		}
	}
	return address, nil
}

func (c *Client) iCloudHref(value, collection string) (string, error) {
	address, err := c.iCloudAddress(value)
	if err != nil {
		return "", err
	}
	name, child := strings.CutPrefix(address.Path, collection)
	if !child || name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/%\\") ||
		strings.ContainsFunc(name, unicode.IsControl) {
		return "", freeBusyEntryAddressInvalid
	}
	// iCloud lists "@" as "%40" but refuses that spelling in a request, so
	// all spellings of one name are requested in the same way.
	return (&url.URL{Path: address.Path}).EscapedPath(), nil
}
