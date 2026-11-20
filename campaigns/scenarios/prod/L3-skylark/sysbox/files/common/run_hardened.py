# -*- coding: utf-8 -*-
#!/usr/bin/env python3
"""Skylark 服务降权包裹器（run_hardened.py <argv...>）。

在被启动的服务进程内：
  1. capset 清空 effective/permitted/inheritable（随后 exec 后按镜像文件 caps 重建最小集），
     并 prctl(PR_CAPBSET_DROP) 移除 CAP_NET_ADMIN/CAP_NET_RAW —— 阻断源地址伪造与网络栈篡改；
  2. 从本进程环境中删除 flag 派生根材料（AUDIT_FLAG 等），避免最终 flag 明文
     残留在常驻服务的 /proc/<pid>/environ（审计高危-1）。

之后 exec 真实服务 —— 服务以降权后的 capability 集合运行。
"""
import ctypes, os, sys

class _CapHeader(ctypes.Structure):
    _fields_ = [("version", ctypes.c_uint32), ("pid", ctypes.c_int)]

class _CapData(ctypes.Structure):
    _fields_ = [("effective", ctypes.c_uint32), ("permitted", ctypes.c_uint32), ("inheritable", ctypes.c_uint32)]

class _CapDataArr(ctypes.Array):
    _length_ = 2
    _type_ = _CapData

def _drop_net_caps():
    libc = ctypes.CDLL(None, use_errno=True)
    hdr = _CapHeader(0x20080522, 0)
    # 保留最小功能集：chown/dac_override/fowner/fsetid/kill/setgid/setuid/setpcap/
    # net_bind_service/sys_chroot/mknod/audit_write/setfcap（bit 0,1,2,3,4,5,6,7,8,10,18,19,27,31）
    keep = 0
    for c in (0, 1, 2, 3, 4, 5, 6, 7, 8, 10, 18, 19, 27, 31):
        keep |= (1 << c)
    d = _CapDataArr(_CapData(keep & 0xFFFFFFFF, keep & 0xFFFFFFFF, 0),
                    _CapData((keep >> 32) & 0xFFFFFFFF, (keep >> 32) & 0xFFFFFFFF, 0))
    if libc.capset(ctypes.byref(hdr), ctypes.byref(d)) != 0:
        sys.stderr.write("capset failed: %d\n" % ctypes.get_errno())
    # bounding set 同步 drop（对后续 exec 生效）
    for cap in (12, 13):  # CAP_NET_ADMIN, CAP_NET_RAW
        libc.prctl(24, cap, 0, 0, 0)

_SCRUB_ENV = ("AUDIT_FLAG", "BF_FLAG", "GW_FLAG", "WF_FLAG", "AF_FLAG", "PGPW", "BPW",
              "RK", "ESEED", "CORR", "ESESSION", "WSEED", "AS", "RA", "K")

if __name__ == "__main__":
    _drop_net_caps()
    for k in _SCRUB_ENV:
        os.environ.pop(k, None)
    if len(sys.argv) < 2:
        sys.stderr.write("usage: run_hardened.py <argv...>\n")
        sys.exit(2)
    os.execvp(sys.argv[1], sys.argv[1:])
