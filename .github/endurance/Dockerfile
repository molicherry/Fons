# Native amd64 Debian userspace for the previously measured cgo toolchain.
FROM python:3.12-slim-trixie@sha256:c0f2c86bffc717a7b42cb53ff6022ff5f51f25f355ef496fca4b06b316e78fcd
ARG UID_NUMBER
ARG GID_NUMBER
RUN apt-get -o Acquire::Retries=3 update && \
    DEBIAN_FRONTEND=noninteractive apt-get -o Acquire::Retries=3 install -y --no-install-recommends \
        git gcc libc6-dev binutils procps util-linux ca-certificates curl unzip \
        postgresql-17=17.12-0+deb13u1 postgresql-client-17=17.12-0+deb13u1 \
        redis-server=5:8.0.2-3+deb13u3 redis-tools=5:8.0.2-3+deb13u3 \
        fonts-liberation libasound2t64 libatk-bridge2.0-0t64 libatk1.0-0t64 \
        libatspi2.0-0t64 libcairo2 libcups2t64 libdbus-1-3 libdrm2 libgbm1 libglib2.0-0t64 \
        libnspr4 libnss3 libpango-1.0-0 libx11-6 libxcb1 libxcomposite1 libxdamage1 \
        libxext6 libxfixes3 libxkbcommon0 libxrandr2 libxss1 libxshmfence1 libgtk-3-0t64 && \
    test "$(gcc -dumpfullversion)" = 14.2.0
RUN curl --proto '=https' --proto-redir '=https' --retry 3 --max-time 240 -fsSL \
        https://storage.googleapis.com/chrome-for-testing-public/154.0.8037.57/linux64/chrome-linux64.zip \
        -o /tmp/chrome.zip && \
    echo 'ceee2972074d441ea7c4ba8bcc0eaab77e7e87680f6653d73d3065851fe10302  /tmp/chrome.zip' | sha256sum -c - && \
    unzip -q /tmp/chrome.zip -d /opt && \
    /opt/chrome-linux64/chrome --version && \
    groupadd --gid "$GID_NUMBER" verifier && \
    useradd --no-create-home --home-dir /r/h --uid "$UID_NUMBER" --gid "$GID_NUMBER" verifier
ENV PATH="/opt/go/bin:/opt/node/bin:/usr/lib/postgresql/17/bin:/usr/local/bin:/usr/bin:/bin" \
    HOME=/r/h GOPATH=/r/gopath GOCACHE=/r/gocache GOMAXPROCS=4 GOWORK=off GOENV=off GOTOOLCHAIN=local \
    TMPDIR=/r/t XDG_CACHE_HOME=/r/cache LANG=C.UTF-8 PYTHONDONTWRITEBYTECODE=1 \
    FONS_F2_BROWSER=/opt/chrome-linux64/chrome FONS_TEST_REDIS_SERVER=/usr/bin/redis-server
COPY run.sh reports.py /check/
USER verifier
WORKDIR /src
ENTRYPOINT ["/bin/bash","/check/run.sh"]
