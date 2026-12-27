FROM docker.m.daocloud.io/library/postgres@sha256:84962f84a57fd2e6333de040999ad81cb6497e10bbf428579955fec06c5db325
USER root
RUN apk add --no-cache openssh-server=10.6_p2-r0 && \
 for u in reporter viewer operator; do adduser -D -s /bin/sh "$u"; passwd -d "$u"; done && \
 mkdir -p /var/empty /lab && chmod 755 /var/empty
RUN adduser -D -s /bin/sh publisher && passwd -d publisher && mkdir -p /srv/publish/artifacts
RUN adduser -D -s /bin/sh exchange && passwd -d exchange && mkdir -p /srv/exchange/files
COPY --chmod=0555 inspect /usr/local/bin/inspect
COPY --chmod=0444 sshd_config /etc/ssh/sshd_config
COPY --chmod=0555 start /start
ENTRYPOINT ["/start"]
