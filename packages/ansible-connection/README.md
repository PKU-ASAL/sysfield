# CyberField Sysbox Ansible Connection

This package lets Ansible address a sandbox guest by its Sysbox topology and
logical node. It uses only the public Sysbox guest execution and file upload
APIs; provider handles, container IDs, VM IDs, Agent identities, and host paths
are not part of the connection protocol.

The supported runtime is `ansible-core 2.21.x`. The package dependency and the
CyberField Worker startup check intentionally enforce the same minor release.

Configure inventory variables:

```yaml
all:
  hosts:
    web:
      ansible_connection: cyberfield_sysbox
      cyberfield_sysbox_url: https://sysbox.example.test
      cyberfield_topology: competition-team-1
      cyberfield_node: web
```

Provide the credential to the trusted Ansible process, never in inventory or a
Scenario Bundle:

```bash
export CYBERFIELD_SYSBOX_TOKEN='...'
export ANSIBLE_CONNECTION_PLUGINS=/path/to/cyberfield_ansible/plugins/connection
ansible-playbook -i inventory.yml playbook.yml
```

`exec_command` and `put_file` are supported. File content is sent as raw bytes
with a SHA-256 integrity header. `fetch_file` and command stdin are explicitly
unsupported in the first version.
