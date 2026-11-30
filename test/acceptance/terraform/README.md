# Acceptance environment

Terraform for **acceptance**, spaceweave's cloud environment for acceptance tests that need
real infrastructure. The everyday acceptance suite runs against containers (Postgres, MinIO,
fake-gcs-server, Azurite). Some behaviour only the real services have, and the manually
dispatched `.github/workflows/acceptance-cloud.yml` tests it against what this Terraform creates.

The environment grows a component at a time. Each cloud root has one CI identity, and each
component grants that identity rights on its own resources only:

| Component | What it adds | Tested by |
|---|---|---|
| Storage | A private bucket (S3, GCS) or storage account and container (Azure) for the blob backends | `acceptance-cloud.yml` jobs `storage-s3`, `storage-gcs` and `storage-azure` |

## Layout

```
aws/  gcp/  azure/          one root per cloud
  versions.tf               Terraform, providers and credentials
  variables.tf              name, region, GitHub environment, local testers
  identity.tf               the environment's CI identity, trusted from GitHub by OIDC
  <component>.tf            one file per component (storage.tf today)
  outputs.tf                github_variables and spaceweave_config
  tests/                    mocked `terraform test` suites
modules/<cloud>/<component>/  the hardened resources a component file calls
```

To add a component (a database, say):

1. Add a module under `modules/<cloud>/<component>/` with its own mocked tests.
2. Add a `<component>.tf` to each root that grants `local.principals` (AWS, Azure) or the service
   account (GCP).
3. Add its `ACCEPTANCE_*` entries to `github_variables`, and a job to `acceptance-cloud.yml`.

Names follow `<name>-<component>-<8 hex>`, for example `spaceweave-acceptance-blobs-0a1b2c3d`.
Azure storage account names allow neither hyphens nor more than 24 characters, so they are
`<account_prefix><8 hex>`.

## The identity

| Cloud | Identity | Trusted through |
|---|---|---|
| AWS | IAM role `/spaceweave/spaceweave-acceptance` | GitHub's IAM OIDC provider, created unless `github_oidc_provider_arn` names one |
| GCP | Service account `spaceweave-acceptance` | A workload identity pool and provider |
| Azure | Managed identity `spaceweave-acceptance` | A federated credential |

Each identity trusts only this repository's `acceptance` GitHub environment, matched exactly on
GitHub's immutable subject (owner and repository IDs, so a recreated repository of the same name
cannot match). The workflow exchanges its OIDC token for credentials, so no cloud key is stored.

Every storage bucket expires anything under `acceptance/` after a day, in case a test run stops
before it cleans up.

## Prerequisites

- Terraform 1.17.2 or later.
- Credentials for the cloud you apply, from your own login:
  - AWS: `aws login`
  - Google Cloud: `gcloud auth application-default login`
  - Azure: `az login`
- An `acceptance` environment in the repository's GitHub settings.

## Apply

From one cloud's directory:

```bash
terraform init
terraform apply                                   # aws
terraform apply -var project_id=<project>         # gcp
terraform apply -var subscription_id=<guid>       # azure
```

State is local by default and ignored by git. Keep it somewhere safe, or add a `backend` block,
because it is what lets you destroy the resources later.

Then copy the outputs into the `acceptance` environment:

```bash
terraform output github_variables     # each key is an environment variable
terraform output -raw role_arn        # aws only: set as the ACCEPTANCE_AWS_ROLE_ARN secret
```

`spaceweave_config` renders the matching `blob:` section of `spaceweave.yaml`.

### Running the real-cloud tests locally

Each root can also grant your own identity, so you can run the tests from your login:

- `aws`: `local_tester_role_arns`
- `gcp`: `local_testers`, which may impersonate the service account
- `azure`: `local_tester_object_ids`

Then set the `SPACEWEAVE_TEST_*` variables the tests read, for example:

```bash
SPACEWEAVE_TEST_S3_BUCKET=<bucket> SPACEWEAVE_TEST_S3_REGION=eu-west-2 \
  go test -run 'TestAccContractOnRealS3' ./internal/platform/blob/s3/
```

## Checks

`make terraform` runs `terraform fmt -check`, `validate` and the mocked `terraform test` suites
in every directory. The tests plan against mocked providers, so they need no cloud credentials
and create nothing.

## Tear down

```bash
terraform destroy
```

The storage buckets are created with `force_destroy`, so a destroy also removes any test data
left in them.
