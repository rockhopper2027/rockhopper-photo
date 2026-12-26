FROM debian:trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends libgtk-3-0t64 liblcms2-2 fonts-noto-cjk xvfb xauth x11-utils xdotool x11-apps ca-certificates util-linux && rm -r /var/lib/apt/lists/*
ENV HOME=/tmp/user GDK_BACKEND=x11
USER 1000:1000
WORKDIR /tmp
