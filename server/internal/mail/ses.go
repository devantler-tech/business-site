package mail

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/mail"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sesv2/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

type sesSender struct {
	client      *sesv2.Client
	credentials *aws.CredentialsCache
}

// NewSES sends through the SES v2 API with temporary credentials obtained by
// exchanging the workload's projected identity token for the configured role.
func NewSES(region, roleARN, from string, token stscreds.IdentityTokenRetriever) (*Sender, error) {
	return newSES(region, roleARN, from, token, nil)
}

func newSES(region, roleARN, from string, token stscreds.IdentityTokenRetriever, client aws.HTTPClient) (*Sender, error) {
	sender, err := mail.ParseAddress(from)
	if region == "" || roleARN == "" || token == nil || err != nil || sender.Name != "" || sender.Address != from {
		return nil, errors.New("mail: invalid sender configuration")
	}
	config := aws.Config{Region: region, HTTPClient: client}
	provider := stscreds.NewWebIdentityRoleProvider(sts.NewFromConfig(config), roleARN, token)
	credentials := aws.NewCredentialsCache(provider, func(o *aws.CredentialsCacheOptions) {
		o.ExpiryWindow = time.Minute
	})
	ses := sesv2.NewFromConfig(config, func(o *sesv2.Options) {
		// The outbox owns delivery retries, including reconciliation of ambiguous submissions.
		o.Retryer = aws.NopRetryer{}
	})
	return &Sender{
		from: mail.Address{Name: "Devantler Tech", Address: sender.Address},
		ses:  &sesSender{client: ses, credentials: credentials},
	}, nil
}

func (s *sesSender) send(ctx context.Context, from, to string, data []byte) error {
	// An STS failure happens before submission and is safe for the outbox to retry.
	credentials, err := s.credentials.Retrieve(ctx)
	if err != nil {
		return errors.New("mail: workload credentials unavailable")
	}
	receipt, err := s.client.SendEmail(ctx, &sesv2.SendEmailInput{
		FromEmailAddress: aws.String(from),
		Destination:      &types.Destination{ToAddresses: []string{to}},
		Content:          &types.EmailContent{Raw: &types.RawMessage{Data: data}},
	}, func(o *sesv2.Options) {
		o.Credentials = aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return credentials, nil
		})
	})
	if err != nil {
		// Without a connection nothing was submitted, so a retry is safe.
		var network *net.OpError
		if errors.As(err, &network) && network.Op == "dial" {
			return errors.New("mail: service unreachable")
		}
		var response *smithyhttp.ResponseError
		if errors.As(err, &response) {
			status := response.HTTPStatusCode()
			if status >= 400 && status < 500 && status != http.StatusRequestTimeout {
				return errors.New("mail: message refused")
			}
		}
		return ErrDeliveryUnconfirmed
	}
	if aws.ToString(receipt.MessageId) == "" {
		return ErrDeliveryUnconfirmed
	}
	return nil
}
