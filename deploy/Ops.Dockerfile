FROM python:3.12-slim-bookworm@sha256:632b142d1919e68b62ff253ce73cec78dc0ea7ae7809f096f50e36311ac3d0b2
COPY ops-requirements.txt /requirements.txt
RUN python -m pip install --disable-pip-version-check --only-binary=:all: --no-cache-dir --require-hashes -r /requirements.txt
ENV PYTHONDONTWRITEBYTECODE=1
COPY --chmod=0555 service /service
USER 65532:65532
ENTRYPOINT ["/service"]
HEALTHCHECK --interval=10s --timeout=5s --retries=6 CMD ["/service","probe"]
