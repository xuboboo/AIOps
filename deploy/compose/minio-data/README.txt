This directory is a build-context marker only.

The MinIO image copies its contents into /data with uid/gid 65532 so that a
fresh named volume mounted at /data is writable by the unprivileged MinIO
server. No application data lives here; production objects are stored in the
`aiops_objects` Docker volume.
