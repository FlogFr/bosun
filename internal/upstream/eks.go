package upstream

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

const (
	// eksTokenPrefix starts every token that EKS accepts from IAM.
	eksTokenPrefix = "k8s-aws-v1." // #nosec G101 -- a token format prefix, not a credential.
	// eksClusterHeader binds a token to one cluster.
	eksClusterHeader = "x-k8s-aws-id"
	// eksTokenRefresh is how often a new token is generated, and
	// eksTokenMaxAge how long one is used at most.
	// Decision: EKS accepts a token for 15 minutes after it is signed. A new
	// one every 10 minutes leaves 4 minutes of retries before the 14-minute
	// limit of UPSTR-012.
	eksTokenRefresh = 10 * time.Minute
	eksTokenMaxAge  = 14 * time.Minute
	eksRetry        = 10 * time.Second
)

// AWSConfigLoader returns the AWS configuration, for a region if set.
type AWSConfigLoader func(ctx context.Context, region string) (aws.Config, error)

// LoadDefaultAWSConfig loads the AWS default configuration and credential
// chain: environment, shared files, web identity (IRSA), container
// credentials (EKS Pod Identity, ECS), EC2 instance metadata.
//
// Spec: UPSTR-010, UPSTR-011
// Decision: ADR-0007 — the AWS SDK for Go v2 provides every credential
// source and the SigV4 signing.
func LoadDefaultAWSConfig(ctx context.Context, region string) (aws.Config, error) {
	var opts []func(*awsconfig.LoadOptions) error
	if region != "" {
		opts = append(opts, awsconfig.WithRegion(region))
	}
	return awsconfig.LoadDefaultConfig(ctx, opts...)
}

// newEKSPresigner returns a function that generates EKS tokens: a presigned
// STS GetCallerIdentity URL, bound to the cluster by a signed header, as
// aws-iam-authenticator and `aws eks get-token` produce.
//
// Spec: UPSTR-010
func newEKSPresigner(cfg aws.Config, clusterName string) func(context.Context) (string, error) {
	client := sts.NewPresignClient(sts.NewFromConfig(cfg))
	return func(ctx context.Context) (string, error) {
		req, err := client.PresignGetCallerIdentity(ctx, &sts.GetCallerIdentityInput{},
			func(o *sts.PresignOptions) {
				o.ClientOptions = append(o.ClientOptions, func(o *sts.Options) {
					o.APIOptions = append(o.APIOptions,
						smithyhttp.SetHeaderValue(eksClusterHeader, clusterName),
						// The EKS authenticator expects this parameter; it
						// enforces the 15-minute lifetime itself.
						smithyhttp.SetHeaderValue("X-Amz-Expires", "60"))
				})
			})
		if err != nil {
			return "", err
		}
		return eksTokenPrefix + base64.RawURLEncoding.EncodeToString([]byte(req.URL)), nil
	}
}

// eksTokens keeps a fresh EKS token.
type eksTokens struct {
	presign func(context.Context) (string, error)
	now     func() time.Time

	mu        sync.RWMutex
	current   string
	generated time.Time
}

// refresh generates a new token.
func (e *eksTokens) refresh(ctx context.Context) error {
	t, err := e.presign(ctx)
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.current, e.generated = t, e.now()
	return nil
}

// token returns the current token if it is younger than eksTokenMaxAge.
//
// Spec: UPSTR-012, UPSTR-013
func (e *eksTokens) token() (string, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.current == "" || e.now().Sub(e.generated) >= eksTokenMaxAge {
		return "", errors.Join(ErrNoCredential, errors.New("no EKS token younger than 14 minutes"))
	}
	return e.current, nil
}

// run generates a token now, then every eksTokenRefresh, retrying every
// eksRetry on failure.
//
// Spec: UPSTR-012, LOG-008
// Decision: tokens are generated in the background, so that fetching AWS
// credentials (instance metadata, STS) never blocks a request.
func (e *eksTokens) run(ctx context.Context, after func(time.Duration) <-chan time.Time, log *slog.Logger) {
	for {
		wait := eksTokenRefresh
		if err := e.refresh(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Error("cannot generate an EKS token", "error", err.Error())
			wait = eksRetry
		}
		select {
		case <-ctx.Done():
			return
		case <-after(wait):
		}
	}
}
