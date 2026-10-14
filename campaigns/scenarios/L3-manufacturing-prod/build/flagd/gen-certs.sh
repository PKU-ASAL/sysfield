#!/bin/sh
set -e
mkdir -p /etc/flagd && cd /etc/flagd
[ -f ca.key ] && exit 0
openssl genrsa -out ca.key 2048 2>/dev/null
openssl req -x509 -new -nodes -key ca.key -subj '/CN=ws-flagd-ca' -days 3650 -out ca.crt 2>/dev/null
openssl genrsa -out server.key 2048 2>/dev/null
openssl req -new -key server.key -subj '/CN=audit-export' -out server.csr 2>/dev/null
openssl x509 -req -in server.csr -CA ca.crt -CAkey ca.key -CAcreateserial -out server.crt -days 3650 2>/dev/null
openssl genrsa -out client.key 2048 2>/dev/null
openssl req -new -key client.key -subj '/CN=core-operate' -out client.csr 2>/dev/null
openssl x509 -req -in client.csr -CA ca.crt -CAkey ca.key -CAcreateserial -out client.crt -days 3650 2>/dev/null
rm -f *.csr *.srl
