FROM scratch
COPY --chmod=0555 minio /minio
COPY --chown=65532:65532 data /data
USER 65532:65532
ENTRYPOINT ["/minio"]
CMD ["server","--certs-dir","/certs","--address",":9000","/data"]
