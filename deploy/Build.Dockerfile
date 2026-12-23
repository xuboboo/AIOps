FROM golang@sha256:a446c5af8caa4baa7ca94c57ed5c790ad749df3e5795c2fbf429c54c6488655a AS tools
FROM scratch
COPY --from=tools /usr/local/go /usr/local/go
COPY --chmod=0555 service /service
USER 65532:65532
ENTRYPOINT ["/service"]
HEALTHCHECK --interval=10s --timeout=5s --retries=6 CMD ["/service","probe"]
