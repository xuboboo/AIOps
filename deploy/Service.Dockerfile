FROM scratch
COPY --chmod=0555 service /service
COPY www/ /www/
USER 65532:65532
ENTRYPOINT ["/service"]
HEALTHCHECK --interval=10s --timeout=5s --retries=6 CMD ["/service","probe"]
