# Build context is the Linux runtime directory produced by releasectl.
# Only configuration defaults travel with the image. Mount the persistent
# scheduler database, configured PHP aliases and instance secrets at runtime.
FROM php:8.3-cli-bookworm
COPY wisemed-cron /usr/local/bin/wisemed-cron
COPY deployments/config.install.yaml /opt/wisemed/config.install.yaml
COPY deployments/help/ /opt/wisemed/help/
RUN sed -i 's/127\.0\.0\.1:19117/0.0.0.0:19117/g;s|http://127.0.0.1:19090|https://us.wisemed.eu|g;s|help_dir: ./help|help_dir: /opt/wisemed/help|' /opt/wisemed/config.install.yaml \
    && mkdir -p /app/deployments && chown -R 10001:10001 /app
WORKDIR /app
USER 10001:10001
VOLUME ["/app/deployments"]
EXPOSE 19117
ENTRYPOINT ["/bin/sh","-ec","cp /opt/wisemed/config.install.yaml /app/deployments/config.install.yaml; exec /usr/local/bin/wisemed-cron \"$@\"","wisemed-cron"]
CMD ["-config","/app/deployments/config.yaml","-showlog"]
