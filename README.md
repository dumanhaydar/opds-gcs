# opds-gcs

A tiny OPDS 1.2 server that turns a Google Cloud Storage bucket into an ebook and comics catalog for [Thorium Reader](https://thorium.edrlab.org/), KOReader, Panels, Chunky, Moon+ Reader and any other OPDS client.

Drop your EPUB, PDF, CBZ and CBR files in a bucket and browse them from your reader. No database, no import step: the folder structure of the bucket is the catalog.

## Features

- Folders of the bucket become navigation feeds, files become downloadable entries
- EPUB, PDF, CBZ, CBR, CB7 out of the box, any extension configurable
- Covers: `Book.jpg` (or `.png`, `.webp`) next to `Book.epub` is used as its cover
- Search by file and folder name (OpenSearch)
- Files are streamed through the server, the bucket stays private
- HTTP Range support (resume, partial reads)
- Optional HTTP Basic Auth
- In-memory listing cache
- Single static binary, distroless image, ready for Cloud Run

## Bucket layout

```
gs://my-library/
├── Manga/
│   └── One Piece/
│       ├── One Piece T01.cbz
│       ├── One Piece T01.jpg      <- cover
│       └── One Piece T02.cbz
└── Novels/
    └── Frank Herbert - Dune.epub
```

Titles are taken from file names (extension removed, `_` turned into spaces).

## Configuration

Every option can be set with a flag or an environment variable.

| Flag | Env | Default | Description |
|---|---|---|---|
| `-bucket` | `GCS_BUCKET` | | Bucket name (required) |
| `-prefix` | `GCS_PREFIX` | | Folder inside the bucket used as the catalog root |
| `-title` | `OPDS_TITLE` | `Library` | Catalog title |
| `-addr` | `OPDS_ADDR` / `PORT` | `:8080` | Listen address |
| `-base-url` | `OPDS_BASE_URL` | auto | Public URL, detected from the request (and `X-Forwarded-Proto`) if empty |
| `-user` | `OPDS_USER` | | Basic Auth user, auth disabled if empty |
| `-password` | `OPDS_PASSWORD` | | Basic Auth password |
| `-extensions` | `OPDS_EXTENSIONS` | `epub,pdf,cbz,cbr,cb7` | Served file types |
| `-cache-ttl` | `OPDS_CACHE_TTL` | `5m` | Folder listing cache, `0` to disable |
| `-search-max` | `OPDS_SEARCH_MAX` | `100` | Maximum search results |

Credentials use [Application Default Credentials](https://cloud.google.com/docs/authentication/application-default-credentials). The identity only needs `roles/storage.objectViewer` on the bucket.

## Run locally

```bash
gcloud auth application-default login
go run ./cmd/opds-gcs -bucket my-library -title "My library"
```

Or with Docker:

```bash
docker run --rm -p 8080:8080 \
  -e GCS_BUCKET=my-library \
  -v ~/.config/gcloud:/home/nonroot/.config/gcloud:ro \
  ghcr.io/dumanhaydar/opds-gcs
```

Then add `http://localhost:8080/opds` as a catalog in your reader.

## Deploy on Cloud Run

```bash
PROJECT=my-project
BUCKET=my-library
REGION=europe-west1
SA=opds-gcs@$PROJECT.iam.gserviceaccount.com

gcloud iam service-accounts create opds-gcs --project $PROJECT
gcloud storage buckets add-iam-policy-binding gs://$BUCKET \
  --member serviceAccount:$SA --role roles/storage.objectViewer

gcloud run deploy opds-gcs --source . \
  --project $PROJECT --region $REGION \
  --service-account $SA \
  --allow-unauthenticated \
  --set-env-vars GCS_BUCKET=$BUCKET,OPDS_TITLE="My library",OPDS_USER=me \
  --set-secrets OPDS_PASSWORD=opds-password:latest
```

`--allow-unauthenticated` is needed because OPDS readers cannot send Google identity tokens. Access is protected by Basic Auth instead, so always set a user and password on a public URL. The password above comes from Secret Manager (`gcloud secrets create opds-password --data-file=-`).

## Endpoints

| Path | Description |
|---|---|
| `/opds` | Catalog root |
| `/opds/{folder}` | Folder feed |
| `/files/{path}` | File download |
| `/search?q=` | Search feed |
| `/opensearch.xml` | OpenSearch description |
| `/healthz` | Health check (never behind auth) |

## Limitations

- Listing hits the bucket on every cache miss: fine for thousands of files per folder
- Search walks the whole bucket, so it gets slow on very large libraries
- Metadata (author, series) is not read from inside the files, only names are used

## Development

```bash
go test ./...
```

Tests run against an in-memory fake bucket, no GCP account needed.

## License

MIT
