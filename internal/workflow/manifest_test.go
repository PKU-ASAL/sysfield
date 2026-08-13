package workflow

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestParseInitializationManifestIsStrict(t *testing.T) {
	raw := []byte(`version: 1
adapter: ansible
playbook: initialize/playbook.yaml
timeout_seconds: 300
values:
  - key: web_proof
    purpose: canary
    generator: {type: random_token, bytes: 24, format: "flag{%s}"}
    expose_as: WEB_PROOF
verifications:
  - key: web_proof
    type: command_digest
    node: service
    argv: [sha256sum, /flag]
`)
	got, err := ParseInitializationManifest(raw, []string{"service"})
	require.NoError(t, err)
	require.Equal(t, "initialize/playbook.yaml", got.Playbook)
	_, err = ParseInitializationManifest(append(raw, []byte("unknown: true\n")...), []string{"service"})
	require.ErrorContains(t, err, "field unknown")
}

func TestValidatePlaybookSecretTasksRequireNoLog(t *testing.T) {
	require.NoError(t, ValidateInitializationPlaybook([]byte(`- hosts: all
  tasks:
    - name: write
      ansible.builtin.copy:
        content: "{{ cyberfield_values.web_proof }}"
        dest: /flag
      no_log: true
`)))
	require.Error(t, ValidateInitializationPlaybook([]byte(`- hosts: all
  tasks:
    - ansible.builtin.copy: {content: "{{ cyberfield_values.web_proof }}", dest: /flag}
`)))
	require.Error(t, ValidateInitializationPlaybook([]byte(`- hosts: all
  connection_plugins: ./plugin
`)))
}
