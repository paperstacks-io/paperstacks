# Permanent cleanup of soft-deleted items

Run the one-shot command from the repository root with the deployed application
image and its existing database and S3 settings.

```sh
docker compose -f deploy/compose.yaml run --rm --no-deps paperstacks ./cleanup
```

The database must already be running. Use the same bucket as the server and
grant list and delete access under `papers/`. A different, empty bucket can
make cleanup appear successful while leaving the real objects behind.

