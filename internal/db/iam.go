package db

// iam.go is the cloud IAM sign-ins (config.AuthAWSIAM, AuthGoogleIAM): a
// short-lived token, sent as the password, made for every physical connection
// from the credentials the cloud's own tools use. Nobody is asked and nothing is
// saved, so such a connection reconnects, opens its query windows and runs the
// client tools as a password's does.
//
// The server asks for the token in clear text and whoever holds it can sign in,
// so it is only ever sent over TLS, to one host.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	rdsauth "github.com/aws/aws-sdk-go-v2/feature/rds/auth"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/config"
	"golang.org/x/oauth2/google"
)

// iamTarget is the server and role a token is for.
type iamTarget struct {
	host string
	port int
	user string
}

// iamTokens makes the token to sign in to a target with; nil for a connection
// that needs none. Safe from any goroutine.
type iamTokens func(ctx context.Context, t iamTarget) (string, error)

// iamTokenTimeout bounds one token request, sign-in helpers and all; a variable
// for tests.
var iamTokenTimeout = connectTimeout

// token is t's token within iamTokenTimeout. The pool detaches a new
// connection's ctx from the request that wanted it, and connect_timeout starts
// at the dial, so without a bound of its own a request that hangs would hang
// for good.
func (tokens iamTokens) token(ctx context.Context, t iamTarget) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, iamTokenTimeout)
	defer cancel()
	token, err := tokens(ctx, t)
	if err != nil && ctx.Err() != nil {
		return "", fmt.Errorf("the cloud sign-in gave no token in time: %w", ctx.Err())
	}
	return token, err
}

// newIAMTokens is opts' tokens. A variable for tests, which have no cloud.
var newIAMTokens = func(opts config.Connection) iamTokens {
	switch opts.AuthMethod {
	case config.AuthAWSIAM:
		return awsTokens(opts.AWSProfile, opts.AWSRegion)
	case config.AuthGoogleIAM:
		return googleTokens()
	}
	return nil
}

// configure has every connection cfg opens sign in with a token of its own.
func (tokens iamTokens) configure(cfg *pgxpool.Config) {
	if tokens == nil {
		return
	}
	cfg.BeforeConnect = func(ctx context.Context, cc *pgx.ConnConfig) error {
		if err := iamTransport(&cc.Config); err != nil {
			return err
		}
		token, err := tokens.token(ctx, iamTarget{host: cc.Host, port: int(cc.Port), user: cc.User})
		if err != nil {
			return err
		}
		cc.Password = token
		return nil
	}
}

// iamTransport refuses a configuration that could send the token unencrypted,
// or to a host it was not made for.
func iamTransport(c *pgconn.Config) error {
	if network, _ := pgconn.NetworkAddress(c.Host, c.Port); network == "unix" {
		return errors.New("IAM sign-in needs a host name: a local socket has no TLS")
	}
	for _, f := range c.Fallbacks {
		if f.Host != c.Host || f.Port != c.Port {
			return errors.New("IAM sign-in takes one host: its token is made for that server")
		}
	}
	if c.TLSConfig == nil || len(c.Fallbacks) > 0 {
		return errors.New("IAM sign-in needs TLS: set SSL Mode to require, verify-ca or verify-full")
	}
	return nil
}

// iamOptions fits co to an IAM sign-in: no password of its own, and TLS. An
// SSL Mode left to libpq's chain becomes require where the chain would allow
// clear text; one chosen that does is refused, as is what iamTransport refuses.
func iamOptions(co *pgmo.ConnectionOptions) error {
	co.Password = ""
	resolve := func() *pgconn.Config {
		cs, err := co.ConnectionString(false)
		if err != nil {
			return nil
		}
		cfg, err := pgconn.ParseConfig(cs)
		if err != nil {
			return nil
		}
		return cfg
	}
	cfg := resolve()
	if cfg == nil {
		return nil // the dial says why
	}
	if co.SSLMode == "" {
		clear := cfg.TLSConfig == nil
		for _, f := range cfg.Fallbacks {
			clear = clear || f.TLSConfig == nil
		}
		if clear {
			co.SSLMode = pgmo.SSLModeRequire
			if cfg = resolve(); cfg == nil {
				return nil
			}
		}
	}
	return iamTransport(cfg)
}

// awsTokens are RDS and Aurora tokens: a request for the endpoint, role and
// region presigned with the AWS credentials, good for 15 minutes. profile and
// region are config.Connection's.
func awsTokens(profile, region string) iamTokens {
	var load []func(*awsconfig.LoadOptions) error
	if profile != "" {
		load = append(load, awsconfig.WithSharedConfigProfile(profile))
	}
	return func(ctx context.Context, t iamTarget) (string, error) {
		where := region
		if where == "" {
			where = rdsRegion(t.host)
		}
		// Loaded each time: `aws sso login` or a new profile then counts at once.
		// The server's region is the default for assuming a role too, which asks
		// STS in one: China's and GovCloud's have no other to fall back on.
		cfg, err := awsconfig.LoadDefaultConfig(ctx, append(slices.Clone(load), awsconfig.WithDefaultRegion(where))...)
		if err != nil {
			return "", fmt.Errorf("the AWS configuration could not be read: %w", err)
		}
		if where == "" {
			where = cfg.Region
		}
		if where == "" {
			return "", fmt.Errorf("no AWS region: %s names none, so give the Region", t.host)
		}
		// The host is signed as text, and the server signs its own name: lower case.
		host := strings.ToLower(strings.TrimSuffix(t.host, "."))
		token, err := rdsauth.BuildAuthToken(ctx, net.JoinHostPort(host, strconv.Itoa(t.port)), where, t.user, cfg.Credentials)
		if err != nil {
			return "", fmt.Errorf("no AWS IAM token; check the AWS credentials (aws sso login, AWS_PROFILE): %w", err)
		}
		return token, nil
	}
}

// rdsRegion is the region in an RDS or Aurora endpoint, "" for any other name:
// "db.abc.eu-west-1.rds.amazonaws.com", and in China
// "db.abc.rds.cn-north-1.amazonaws.com.cn".
func rdsRegion(host string) string {
	labels := strings.Split(strings.ToLower(strings.TrimSuffix(host, ".")), ".")
	for i := 1; i+1 < len(labels); i++ {
		if labels[i] != "rds" {
			continue
		}
		if labels[i+1] == "amazonaws" {
			return labels[i-1]
		}
		if i+2 < len(labels) && labels[i+2] == "amazonaws" {
			return labels[i+1]
		}
	}
	return ""
}

// googleLoginScope is the one scope a Cloud SQL login token needs, and the only
// one pgMS sends to a database server.
const googleLoginScope = "https://www.googleapis.com/auth/sqlservice.login"

// googleTokenURL is Google's OAuth token endpoint; a variable for tests.
var googleTokenURL = google.Endpoint.TokenURL

// googleTokens are Cloud SQL login tokens from the Application Default
// Credentials, each used until it nears its expiry (an hour).
func googleTokens() iamTokens {
	// A lock whose wait ends with ctx: a sync.Mutex's would outlast a Cancel.
	lock := make(chan struct{}, 1)
	var token string
	var expires time.Time
	return func(ctx context.Context, _ iamTarget) (string, error) {
		select {
		case lock <- struct{}{}:
			defer func() { <-lock }()
		case <-ctx.Done():
			return "", ctx.Err()
		}
		if token != "" && time.Until(expires) > 5*time.Minute {
			return token, nil
		}
		t, exp, err := googleToken(ctx)
		if err != nil {
			return "", fmt.Errorf("no Google IAM token; check the Application Default Credentials (gcloud auth application-default login): %w", err)
		}
		token, expires = t, exp
		return token, nil
	}
}

func googleToken(ctx context.Context) (string, time.Time, error) {
	creds, err := google.FindDefaultCredentials(ctx, googleLoginScope)
	if err != nil {
		return "", time.Time{}, err
	}
	var file struct {
		Type         string `json:"type"`
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
		RefreshToken string `json:"refresh_token"`
	}
	// A machine's own credentials, from the metadata server: it may ignore the
	// scope asked for and give the machine's, and its answer does not say which.
	if len(creds.JSON) == 0 {
		return "", time.Time{}, errors.New("the token of a Google Cloud machine's own service account cannot be limited to the database login; " +
			"use a credentials file (GOOGLE_APPLICATION_CREDENTIALS) or gcloud auth application-default login")
	}
	if err := json.Unmarshal(creds.JSON, &file); err != nil {
		return "", time.Time{}, errors.New("the credentials file is not JSON")
	}
	// oauth2 drops the scope for a person's credentials, and the token would then
	// open the whole Google Cloud account to the database server it is sent to.
	switch file.Type {
	case string(google.AuthorizedUser):
		return googleUserToken(ctx, url.Values{
			"grant_type": {"refresh_token"}, "scope": {googleLoginScope},
			"client_id": {file.ClientID}, "client_secret": {file.ClientSecret},
			"refresh_token": {file.RefreshToken},
		})
	case string(google.ExternalAccountAuthorizedUser):
		return "", time.Time{}, errors.New("a workforce identity's token cannot be limited to the database login; use a service account or impersonation")
	}
	t, err := creds.TokenSource.Token()
	if err != nil {
		return "", time.Time{}, err
	}
	return t.AccessToken, t.Expiry, nil
}

// googleUserToken asks for a person's token limited to googleLoginScope, and
// refuses a wider one.
func googleUserToken(ctx context.Context, form url.Values) (string, time.Time, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, googleTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", time.Time{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", time.Time{}, err
	}
	defer resp.Body.Close()
	var body struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
		Scope       string `json:"scope"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body); err != nil {
		return "", time.Time{}, fmt.Errorf("the token answer (%s) is not JSON", resp.Status)
	}
	switch {
	case body.Error != "":
		return "", time.Time{}, errors.New(strings.TrimSuffix(body.Error+": "+body.Description, ": "))
	case resp.StatusCode != http.StatusOK || body.AccessToken == "":
		return "", time.Time{}, fmt.Errorf("the token request failed: %s", resp.Status)
	case !googleLoginOnly(body.Scope):
		return "", time.Time{}, errors.New("the token was not limited to the database login, so it was not sent")
	}
	return body.AccessToken, time.Now().Add(time.Duration(body.ExpiresIn) * time.Second), nil
}

// googleLoginOnly reports whether a token's scopes are googleLoginScope and at
// most the two that only say who its owner is.
func googleLoginOnly(scopes string) bool {
	login := false
	for _, s := range strings.Fields(scopes) {
		switch s {
		case googleLoginScope:
			login = true
		case "openid", "https://www.googleapis.com/auth/userinfo.email":
		default:
			return false
		}
	}
	return login
}
