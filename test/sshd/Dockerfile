# A bare ssh target for pigeon's integration tests: sshd, a login shell and
# nothing pigeon-specific. Build with RSYNC=0 to test the SFTP transfer path.
FROM alpine:3.20
ARG RSYNC=1
ARG LOGIN_SHELL=/bin/bash
RUN apk add --no-cache openssh-server bash zsh \
 && if [ "$RSYNC" = 1 ]; then apk add --no-cache rsync; fi \
 && ssh-keygen -A \
 && adduser -D -s "$LOGIN_SHELL" tester \
 && echo 'tester:*' | chpasswd -e \
 && mkdir -p /home/tester/.ssh /home/tester/tools \
 && printf '#!/bin/sh\necho login-path-ok\n' > /home/tester/tools/pigeon-it-tool \
 && chmod +x /home/tester/tools/pigeon-it-tool \
 && echo 'export PATH="$HOME/tools:$PATH"' > /home/tester/.bash_profile \
 && echo 'export PATH="$HOME/tools:$PATH"' > /home/tester/.zprofile \
 && chown -R tester:tester /home/tester \
 && printf 'StrictModes no\nMaxSessions 64\nPasswordAuthentication no\n' >> /etc/ssh/sshd_config
EXPOSE 22
CMD ["/usr/sbin/sshd", "-D", "-e"]
