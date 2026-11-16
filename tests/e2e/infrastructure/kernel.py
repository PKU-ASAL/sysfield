"""Static worker-kernel requirements, never a substitute for guest readiness."""
import re

import yaml

REQUIRED_BUILTINS = (
    'CONFIG_64BIT', 'CONFIG_X86_64', 'CONFIG_VIRTIO_MMIO',
    'CONFIG_VIRTIO_MMIO_CMDLINE_DEVICES', 'CONFIG_VIRTIO_BLK',
    'CONFIG_VIRTIO_NET', 'CONFIG_EXT4_FS', 'CONFIG_DEVTMPFS',
    'CONFIG_DEVTMPFS_MOUNT', 'CONFIG_NAMESPACES', 'CONFIG_NET_NS',
    'CONFIG_PID_NS', 'CONFIG_CGROUPS', 'CONFIG_MEMCG', 'CONFIG_CGROUP_BPF',
    'CONFIG_OVERLAY_FS', 'CONFIG_VETH', 'CONFIG_BRIDGE', 'CONFIG_NETFILTER',
    'CONFIG_NF_CONNTRACK', 'CONFIG_NF_NAT', 'CONFIG_NF_TABLES',
    'CONFIG_WIREGUARD', 'CONFIG_TUN', 'CONFIG_BPF', 'CONFIG_BPF_SYSCALL',
    'CONFIG_BPF_JIT', 'CONFIG_DEBUG_INFO_BTF', 'CONFIG_KPROBES',
    'CONFIG_KPROBE_EVENTS', 'CONFIG_UPROBES', 'CONFIG_UPROBE_EVENTS',
    'CONFIG_PERF_EVENTS', 'CONFIG_FTRACE', 'CONFIG_BPF_EVENTS',
    # Docker 29 bridge networking installs rules in the raw table.
    'CONFIG_IP_NF_RAW',
    # The pinned tracing policy hooks security_path_*.
    'CONFIG_SECURITY', 'CONFIG_SECURITY_PATH',
    # sysfield-access forwarding and isolation rules.
    'CONFIG_IP_NF_MANGLE', 'CONFIG_NETFILTER_XT_MATCH_CONNTRACK', 'CONFIG_NETFILTER_XT_MATCH_COMMENT',
    'CONFIG_NETFILTER_XT_MATCH_MULTIPORT', 'CONFIG_NETFILTER_XT_MARK',
    # Sysbox per-topology rules use `nft` ip tables with conntrack and NAT.
    'CONFIG_NF_TABLES_IPV4', 'CONFIG_NFT_CT', 'CONFIG_NFT_NAT', 'CONFIG_NFT_MASQ',
    # Docker, the access gateway and Sysbox share the nft backend of iptables.
    'CONFIG_NFT_COMPAT',
)


def check_config(text: str) -> dict:
    values = {}
    for line in text.splitlines():
        match = re.fullmatch(r'(CONFIG_[A-Z0-9_]+)=(.*)', line)
        disabled = re.fullmatch(r'# (CONFIG_[A-Z0-9_]+) is not set', line)
        if match:
            key, value = match.groups()
        elif disabled:
            key, value = disabled[1], 'n'
        else:
            continue
        if key in values:
            raise ValueError('duplicate kernel option')
        values[key] = value
    missing = [key for key in REQUIRED_BUILTINS if values.get(key) != 'y']
    return {'configuration_ready': not missing, 'missing_builtins': missing,
            'runtime_verified': False}


def missing_policy_hooks(system_map: str, policy: str) -> list[str]:
    """Kprobe targets of a TracingPolicy that the kernel does not define.

    Tetragon refuses the whole policy when one call is missing, and some hooks
    only exist from a given kernel release, which no config option can add.
    """
    functions = set()
    for line in system_map.splitlines():
        parts = line.split()
        if len(parts) >= 3 and parts[1] in 'tT':
            functions.add(parts[2])
    missing = []
    for document in yaml.safe_load_all(policy):
        for probe in ((document or {}).get('spec') or {}).get('kprobes') or []:
            name = f"__x64_{probe['call']}" if probe.get('syscall') else probe['call']
            if name not in functions and name not in missing:
                missing.append(name)
    return missing
