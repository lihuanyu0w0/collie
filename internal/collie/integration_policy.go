package collie

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
)

const (
	collieLocalOnlyEnv            = "COLLIE_LOCAL_ONLY"
	collieDisabledIntegrationsEnv = "COLLIE_DISABLED_INTEGRATIONS"
)

// IntegrationPolicy governs which optional external integrations may be
// registered, polled, or configured by the Hub. Local core workflows and
// peer-to-peer Pals are always unaffected.
type IntegrationPolicy struct {
	LocalOnly     bool
	DisabledKinds map[string]bool
}

// IntegrationPolicyView is the sanitized API summary exposed by
// GET /api/super/integrations.
type IntegrationPolicyView struct {
	LocalOnly            bool     `json:"local_only"`
	DisabledIntegrations []string `json:"disabled_integrations"`
}

type integrationPolicyDisabledError struct {
	kind   string
	reason string
}

func (e *integrationPolicyDisabledError) Error() string {
	if e == nil {
		return "integration disabled by policy"
	}
	return e.reason
}

func isIntegrationPolicyDisabledErr(err error) bool {
	var pe *integrationPolicyDisabledError
	return errors.As(err, &pe)
}

func loadIntegrationPolicyFromEnv() IntegrationPolicy {
	p := IntegrationPolicy{
		LocalOnly:     envTruthy(os.Getenv(collieLocalOnlyEnv)),
		DisabledKinds: map[string]bool{},
	}
	raw := strings.TrimSpace(os.Getenv(collieDisabledIntegrationsEnv))
	if raw != "" {
		for _, tok := range strings.FieldsFunc(raw, func(r rune) bool {
			return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n'
		}) {
			k := strings.ToLower(strings.TrimSpace(tok))
			if k != "" {
				p.DisabledKinds[k] = true
			}
		}
	}
	return p
}

// isThirdPartyCloudIntegrationKind reports whether kind relies on a
// third-party vendor cloud relay/API rather than local-only or P2P transport.
func isThirdPartyCloudIntegrationKind(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case feishuKind, telegramKind, wechatKind, "github":
		return true
	default:
		return false
	}
}

func (p IntegrationPolicy) IsDisabled(kind string) bool {
	k := strings.ToLower(strings.TrimSpace(kind))
	if k == "" {
		return false
	}
	if p.LocalOnly && isThirdPartyCloudIntegrationKind(k) {
		return true
	}
	return p.DisabledKinds[k]
}

func (p IntegrationPolicy) DisabledError(kind string) error {
	k := strings.ToLower(strings.TrimSpace(kind))
	if p.LocalOnly && isThirdPartyCloudIntegrationKind(k) {
		return &integrationPolicyDisabledError{
			kind:   k,
			reason: fmt.Sprintf("integration %q is disabled by %s=1 policy", k, collieLocalOnlyEnv),
		}
	}
	if p.DisabledKinds[k] {
		return &integrationPolicyDisabledError{
			kind:   k,
			reason: fmt.Sprintf("integration %q is disabled by %s policy", k, collieDisabledIntegrationsEnv),
		}
	}
	return nil
}

func (p IntegrationPolicy) View() IntegrationPolicyView {
	disabled := make([]string, 0, len(p.DisabledKinds)+4)
	seen := map[string]bool{}
	if p.LocalOnly {
		for _, k := range []string{feishuKind, telegramKind, wechatKind, "github"} {
			disabled = append(disabled, k)
			seen[k] = true
		}
	}
	for k := range p.DisabledKinds {
		if !seen[k] {
			disabled = append(disabled, k)
			seen[k] = true
		}
	}
	sort.Strings(disabled)
	return IntegrationPolicyView{
		LocalOnly:            p.LocalOnly,
		DisabledIntegrations: disabled,
	}
}

func (m *IntegrationManager) Policy() IntegrationPolicy {
	if m == nil {
		return loadIntegrationPolicyFromEnv()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.policy
}

func (m *IntegrationManager) IsLocalOnly() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.policy.LocalOnly
}

func (m *IntegrationManager) IsKindDisabled(kind string) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.policy.IsDisabled(kind)
}

func (m *IntegrationManager) DisabledError(kind string) error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.policy.DisabledError(kind)
}
