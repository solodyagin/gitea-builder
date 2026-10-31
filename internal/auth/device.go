package auth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"gitea-builder/internal/config"
)

var (
	ErrDeviceUnavailable = errors.New("Zitadel is unavailable")
	ErrDeviceExpired     = errors.New("device authorization expired; start again")
	ErrDeviceDenied      = errors.New("device authorization denied")
	ErrDeviceUnknown     = errors.New("unknown device authorization")
)

type DeviceAuthorization struct {
	FlowID                  string `json:"flow_id"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete,omitempty"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
}

type DeviceResult struct {
	Status   string   `json:"status"`
	Interval int      `json:"interval"`
	Issuer   string   `json:"-"`
	Subject  string   `json:"-"`
	Username string   `json:"-"`
	Roles    []string `json:"-"`
}

type deviceAttempt struct {
	mu       sync.Mutex
	code     string
	expires  time.Time
	nextPoll time.Time
	interval int
}

type DeviceFlow struct {
	configuration  config.Zitadel
	client         *http.Client
	mu             sync.Mutex
	provider       *oidc.Provider
	deviceEndpoint string
	tokenEndpoint  string
	attempts       map[string]*deviceAttempt
	now            func() time.Time
}

// NewDeviceFlow создаёт ограниченное хранилище попыток; discovery выполняется только при первом входе.
func NewDeviceFlow(configuration config.Zitadel) *DeviceFlow {
	return &DeviceFlow{configuration: configuration, client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}, attempts: map[string]*deviceAttempt{}, now: time.Now}
}

// discover проверяет issuer и получает адреса OIDC, сохраняя настройки для последующих попыток.
func (flow *DeviceFlow) discover(ctx context.Context) error {
	if !flow.configuration.Enabled {
		return ErrDeviceUnavailable
	}
	flow.mu.Lock()
	defer flow.mu.Unlock()
	if flow.provider != nil {
		return nil
	}
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, flow.client), flow.configuration.Issuer)
	if err != nil {
		return ErrDeviceUnavailable
	}
	var metadata struct {
		DeviceEndpoint string `json:"device_authorization_endpoint"`
		TokenEndpoint  string `json:"token_endpoint"`
		JWKSURI        string `json:"jwks_uri"`
	}
	if provider.Claims(&metadata) != nil {
		return ErrDeviceUnavailable
	}
	for _, endpoint := range []string{metadata.DeviceEndpoint, metadata.TokenEndpoint, metadata.JWKSURI} {
		if config.ValidateZitadelURL(endpoint) != nil {
			return ErrDeviceUnavailable
		}
	}
	flow.provider, flow.deviceEndpoint, flow.tokenEndpoint = provider, metadata.DeviceEndpoint, metadata.TokenEndpoint
	return nil
}

// post отправляет форму провайдеру с таймаутом и ограничивает размер ответа, не раскрывая его ошибки.
func (flow *DeviceFlow) post(ctx context.Context, endpoint string, values url.Values, output any) (int, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(values.Encode()))
	if err != nil {
		return 0, ErrDeviceUnavailable
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := flow.client.Do(request)
	if err != nil {
		return 0, ErrDeviceUnavailable
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1024*1024+1))
	if err != nil || len(body) > 1024*1024 || json.Unmarshal(body, output) != nil {
		return 0, ErrDeviceUnavailable
	}
	return response.StatusCode, nil
}

// Start получает код подтверждения; секретный device_code остаётся только в памяти сервера.
func (flow *DeviceFlow) Start(ctx context.Context) (DeviceAuthorization, error) {
	if err := flow.discover(ctx); err != nil {
		return DeviceAuthorization{}, err
	}
	// Резервируем слот до запроса к провайдеру, чтобы параллельные запросы не обходили лимит.
	handle := Random()
	flow.mu.Lock()
	for key, attempt := range flow.attempts {
		if !flow.now().Before(attempt.expires) {
			delete(flow.attempts, key)
		}
	}
	if len(flow.attempts) >= 1024 {
		flow.mu.Unlock()
		return DeviceAuthorization{}, ErrDeviceUnavailable
	}
	flow.attempts[handle] = &deviceAttempt{expires: flow.now().Add(time.Minute)}
	flow.mu.Unlock()
	keep := false
	defer func() {
		if !keep {
			flow.remove(handle)
		}
	}()
	var response struct {
		DeviceAuthorization
		DeviceCode string `json:"device_code"`
	}
	scopes := []string{"openid", "profile"}
	keys := make([]string, 0, len(flow.configuration.RoleMapping))
	for key := range flow.configuration.RoleMapping {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		scopes = append(scopes, "urn:zitadel:iam:org:project:role:"+key)
	}
	status, err := flow.post(ctx, flow.deviceEndpoint, url.Values{"client_id": {flow.configuration.ClientID}, "scope": {strings.Join(scopes, " ")}}, &response)
	if err != nil || status != http.StatusOK || response.DeviceCode == "" || response.UserCode == "" || response.ExpiresIn < 1 || response.ExpiresIn > 3600 {
		return DeviceAuthorization{}, ErrDeviceUnavailable
	}
	if config.ValidateZitadelURL(response.VerificationURI) != nil {
		return DeviceAuthorization{}, ErrDeviceUnavailable
	}
	if response.VerificationURIComplete != "" && config.ValidateZitadelURL(response.VerificationURIComplete) != nil {
		return DeviceAuthorization{}, ErrDeviceUnavailable
	}
	if response.Interval < 5 {
		response.Interval = 5
	}
	if response.Interval > 3600 {
		return DeviceAuthorization{}, ErrDeviceUnavailable
	}
	flow.mu.Lock()
	flow.attempts[handle] = &deviceAttempt{code: response.DeviceCode, expires: flow.now().Add(time.Duration(response.ExpiresIn) * time.Second), interval: response.Interval, nextPoll: flow.now().Add(time.Duration(response.Interval) * time.Second)}
	flow.mu.Unlock()
	keep = true
	response.FlowID = handle
	return response.DeviceAuthorization, nil
}

// remove забывает попытку после успешного входа, отказа или истечения срока действия.
func (flow *DeviceFlow) remove(handle string) {
	flow.mu.Lock()
	delete(flow.attempts, handle)
	flow.mu.Unlock()
}

// Poll соблюдает интервал RFC 8628, проверяет подпись ID token и однократно возвращает идентичность.
func (flow *DeviceFlow) Poll(ctx context.Context, handle string) (DeviceResult, error) {
	flow.mu.Lock()
	attempt := flow.attempts[handle]
	flow.mu.Unlock()
	if attempt == nil {
		return DeviceResult{}, ErrDeviceUnknown
	}
	attempt.mu.Lock()
	defer attempt.mu.Unlock()
	if attempt.code == "" || !flow.now().Before(attempt.expires) {
		flow.remove(handle)
		return DeviceResult{}, ErrDeviceExpired
	}
	result := DeviceResult{Status: "authorization_pending", Interval: attempt.interval}
	if flow.now().Before(attempt.nextPoll) {
		return result, nil
	}
	attempt.nextPoll = flow.now().Add(time.Duration(attempt.interval) * time.Second)
	var response struct {
		Error       string `json:"error"`
		IDToken     string `json:"id_token"`
		AccessToken string `json:"access_token"`
	}
	status, err := flow.post(ctx, flow.tokenEndpoint, url.Values{"client_id": {flow.configuration.ClientID}, "grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}, "device_code": {attempt.code}}, &response)
	if err != nil {
		return DeviceResult{}, err
	}
	switch response.Error {
	case "authorization_pending":
		return result, nil
	case "slow_down":
		attempt.interval += 5
		attempt.nextPoll = flow.now().Add(time.Duration(attempt.interval) * time.Second)
		return DeviceResult{Status: "slow_down", Interval: attempt.interval}, nil
	case "access_denied":
		attempt.code = ""
		flow.remove(handle)
		return DeviceResult{}, ErrDeviceDenied
	case "expired_token":
		attempt.code = ""
		flow.remove(handle)
		return DeviceResult{}, ErrDeviceExpired
	}
	// После обмена попытка больше не пригодна для входа, в том числе при неверном ID token.
	attempt.code = ""
	flow.remove(handle)
	if status != http.StatusOK || response.Error != "" || response.IDToken == "" {
		return DeviceResult{}, ErrDeviceUnavailable
	}
	token, err := flow.provider.VerifierContext(oidc.ClientContext(ctx, flow.client), &oidc.Config{ClientID: flow.configuration.ClientID}).Verify(ctx, response.IDToken)
	if err != nil || token.Subject == "" || len(token.Subject) > 255 || strings.TrimSpace(token.Subject) != token.Subject {
		return DeviceResult{}, ErrDeviceDenied
	}
	var claims struct {
		AuthorizedParty string          `json:"azp"`
		Username        string          `json:"preferred_username"`
		Roles           json.RawMessage `json:"urn:zitadel:iam:org:project:roles"`
	}
	if token.Claims(&claims) != nil || ((len(token.Audience) > 1 && claims.AuthorizedParty == "") || (claims.AuthorizedParty != "" && claims.AuthorizedParty != flow.configuration.ClientID)) {
		return DeviceResult{}, ErrDeviceDenied
	}
	if token.AccessTokenHash != "" && token.VerifyAccessToken(response.AccessToken) != nil {
		return DeviceResult{}, ErrDeviceDenied
	}
	roles, err := projectRoles(claims.Roles)
	// Некорректный claim не даёт прав, но позволяет отозвать старые локальные сессии.
	if err != nil {
		roles = nil
	}
	return DeviceResult{Status: "authorized", Issuer: token.Issuer, Subject: token.Subject, Username: claims.Username, Roles: roles}, nil
}
