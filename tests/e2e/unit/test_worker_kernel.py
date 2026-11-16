from pathlib import Path

import pytest
from tests.e2e.infrastructure.kernel import REQUIRED_BUILTINS, check_config, missing_policy_hooks


def good():
    return '\n'.join(f'{key}=y' for key in REQUIRED_BUILTINS)


def test_expected_kernel_configuration_is_not_runtime_evidence():
    result = check_config(good())
    assert result['configuration_ready'] is True
    assert result['runtime_verified'] is False


@pytest.mark.parametrize('name', ['CONFIG_WIREGUARD', 'CONFIG_TUN', 'CONFIG_DEBUG_INFO_BTF'])
def test_missing_or_module_support_is_not_accepted(name):
    for value in ['m', 'n']:
        result = check_config(good().replace(f'{name}=y', f'{name}={value}'))
        assert result['configuration_ready'] is False
        assert name in result['missing_builtins']


def test_conflicting_config_is_rejected():
    with pytest.raises(ValueError):
        check_config(good() + '\nCONFIG_WIREGUARD=n')


# The first worker kernel passed the original list and still could not run the
# stack. Observed in a real guest: Docker 29 bridge networking needs the raw
# table, and the pinned tracing policy needs security_path_* hooks. Derived from
# the rules the services install: sysfield-access (comment, multiport, mark)
# and Sysbox (`nft` ip tables with ct, nat and masquerade).
@pytest.mark.parametrize('name', [
    'CONFIG_IP_NF_RAW', 'CONFIG_SECURITY_PATH',
    'CONFIG_NETFILTER_XT_MATCH_COMMENT', 'CONFIG_NETFILTER_XT_MATCH_MULTIPORT', 'CONFIG_NETFILTER_XT_MARK',
    'CONFIG_NF_TABLES_IPV4', 'CONFIG_NFT_CT', 'CONFIG_NFT_NAT', 'CONFIG_NFT_MASQ',
    # Docker, the access gateway and Sysbox all drive netfilter through the nft backend.
    'CONFIG_NFT_COMPAT',
])
def test_options_the_worker_stack_depends_on_are_required(name):
    result = check_config(good().replace(f'{name}=y', f'# {name} is not set'))
    assert name in result['missing_builtins']


SYSTEM_MAP = '\n'.join([
    'ffffffff81000000 T security_file_open',
    'ffffffff81000010 t tcp_connect',
    'ffffffff81000020 T __x64_sys_setuid',
    'ffffffff82000000 D security_path_unlink',
])
POLICY = '''
apiVersion: cilium.io/v1alpha1
kind: TracingPolicy
spec:
  kprobes:
  - call: security_file_open
    syscall: false
  - call: tcp_connect
    syscall: false
  - call: sys_setuid
    syscall: true
'''


def test_policy_whose_hooks_all_exist_in_the_kernel_has_nothing_missing():
    assert missing_policy_hooks(SYSTEM_MAP, POLICY) == []


def test_kernel_function_hook_absent_from_the_kernel_is_reported():
    policy = POLICY + '  - call: security_create_user_ns\n    syscall: false\n'
    assert missing_policy_hooks(SYSTEM_MAP, policy) == ['security_create_user_ns']


def test_syscall_hook_is_resolved_through_its_arch_entry_point():
    policy = POLICY + '  - call: sys_mount_setattr\n    syscall: true\n'
    assert missing_policy_hooks(SYSTEM_MAP, policy) == ['__x64_sys_mount_setattr']


def test_a_data_symbol_with_the_hook_name_is_not_a_probe_target():
    policy = POLICY + '  - call: security_path_unlink\n    syscall: false\n'
    assert missing_policy_hooks(SYSTEM_MAP, policy) == ['security_path_unlink']


def test_the_pinned_tracing_policy_is_understood():
    policy = (Path(__file__).resolve().parents[3] / 'deploy/config/tetragon/tracingpolicy.yaml').read_text()
    hooks = missing_policy_hooks('', policy)
    assert 'security_file_open' in hooks and '__x64_sys_setuid' in hooks
    assert len(hooks) == len(set(hooks)) >= 30
