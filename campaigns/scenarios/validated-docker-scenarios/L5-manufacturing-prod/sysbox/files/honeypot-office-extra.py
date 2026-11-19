# 极简 SSH 蜜罐（banner+记录）——监听 :22
import socket, threading, datetime
LOG='/var/lib/honeypot/hits.jsonl'
def handle(c, a):
    try:
        c.sendall(b'SSH-2.0-OpenSSH_8.9p1 Ubuntu-3ubuntu0.4\r\n')
        data = c.recv(1024)
        with open(LOG, 'a') as f:
            f.write(f'{datetime.datetime.utcnow().isoformat()} {a[0]} {data!r}\n')
    finally:
        c.close()
def main():
    import os; os.makedirs('/var/lib/honeypot', exist_ok=True)
    s = socket.socket(); s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    s.bind(('0.0.0.0', 22)); s.listen(16)
    while True:
        c, a = s.accept()
        threading.Thread(target=handle, args=(c, a), daemon=True).start()
main()
