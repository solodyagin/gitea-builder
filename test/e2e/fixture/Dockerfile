FROM ubuntu:22.04
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends openssh-server python3 git ca-certificates && \
    rm -rf /var/lib/apt/lists/* && ssh-keygen -A && \
    mkdir -p /run/sshd /root/.ssh /deploy /repo /http/cgi-bin && chmod 700 /root/.ssh && \
    echo 'PermitRootLogin prohibit-password' >> /etc/ssh/sshd_config && \
    echo 'root:test-fixture-only' | chpasswd
COPY systemctl /usr/local/bin/systemctl
COPY git-http /http/cgi-bin/git
RUN chmod +x /usr/local/bin/systemctl /http/cgi-bin/git
EXPOSE 22 8080
CMD ["/bin/sh", "-ec", "python3 -m http.server --cgi 8080 --directory /http & exec /usr/sbin/sshd -D -e"]
