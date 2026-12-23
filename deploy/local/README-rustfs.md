# Local RustFS for Engine uploads

This starts the S3-compatible RustFS service for local Engine development. Both ports bind to loopback: S3 API `127.0.0.1:9000`, Console `127.0.0.1:9001`. RustFS data persists in named Docker volumes.

```sh
cd deploy/local
cp rustfs.local.env.example rustfs.local.env
# Replace both credential values in rustfs.local.env with unique random values.
docker compose --env-file rustfs.local.env -f rustfs.compose.yaml up -d
curl --fail http://127.0.0.1:9000/health/ready
```

For a host-run Engine, `scripts/restart-server.sh` reads `deploy/local/rustfs.local.env` and supplies the matching S3 endpoint, region, bucket, and credentials automatically. The script still reads the Engine database and other settings from `.env.local`. The equivalent storage variables are:

```sh
UNDAKIT_STORAGE_BACKEND=s3
UNDAKIT_STORAGE_S3_ENDPOINT=http://127.0.0.1:9000
UNDAKIT_STORAGE_S3_REGION=us-east-1
UNDAKIT_STORAGE_S3_BUCKET=undakit-local
UNDAKIT_STORAGE_S3_ACCESS_KEY=<same value as RUSTFS_ACCESS_KEY>
UNDAKIT_STORAGE_S3_SECRET_KEY=<same value as RUSTFS_SECRET_KEY>
UNDAKIT_STORAGE_S3_USE_SSL=false
```

New sites inherit S3 storage when Engine starts with these variables; Engine assigns per-site bucket names. Existing sites keep their recorded `file_storage` value and need their storage assignment changed by the normal site provisioning/administration path before their files use RustFS. Do not expose the S3 credentials to either browser client. Browser uploads continue through Engine's authenticated multipart upload route, and public storefront images are served through Engine's tenant-scoped public file route.

To stop the service while keeping files:

```sh
docker compose --env-file rustfs.local.env -f rustfs.compose.yaml down
```
