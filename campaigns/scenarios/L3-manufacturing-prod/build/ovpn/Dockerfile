FROM docker.1ms.run/library/alpine:3.20
RUN apk add --no-cache openvpn easy-rsa bash iptables ip6tables
COPY common/hardened /opt/hardened/run
COPY ovpn/hardened-vpn.sh /opt/hardened-vpn/run
RUN chmod 755 /opt/hardened/run /opt/hardened-vpn/run
USER root
EXPOSE 1194/udp

RUN mkdir -p /etc/openvpn && \
    export EASYRSA_BATCH=1 EASYRSA_REQ_CN=manufacturing-vpn && \
    /usr/share/easy-rsa/easyrsa --pki-dir=/etc/openvpn/pki init-pki && \
    /usr/share/easy-rsa/easyrsa --pki-dir=/etc/openvpn/pki build-ca nopass && \
    unset EASYRSA_REQ_CN && \
    /usr/share/easy-rsa/easyrsa --pki-dir=/etc/openvpn/pki build-server-full server nopass && \
    /usr/share/easy-rsa/easyrsa --pki-dir=/etc/openvpn/pki build-client-full supplier nopass && \
    /usr/share/easy-rsa/easyrsa --pki-dir=/etc/openvpn/pki build-client-full svc_backup nopass
