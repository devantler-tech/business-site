# Build context is ONLY runtime-dist/package.<id>, never the source checkout.
# CI verifies the publisher's keyless signature on this digest; includes system CA roots.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
WORKDIR /app
COPY --chown=65532:65532 business-site build-receipt.json README.md MIGRATIONS.md /app/
COPY --chown=65532:65532 public/ /app/public/
COPY --chown=65532:65532 notices/ /app/notices/
USER 65532:65532
EXPOSE 8080
STOPSIGNAL SIGTERM
ENTRYPOINT ["/app/business-site"]
CMD ["--public", "/app/public", "--listen", "0.0.0.0:8080"]
