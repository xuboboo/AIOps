FROM golang@sha256:dc40a13b61304647ed7e5d581d246b86413dfc29d63c6d018310feb93cd98fc0 AS tools
FROM scratch
COPY --from=tools /usr/local/go /usr/local/go
COPY --chmod=0555 service /service
USER 65532:65532
ENTRYPOINT ["/service"]
HEALTHCHECK --interval=10s --timeout=5s --retries=6 CMD ["/service","probe"]
