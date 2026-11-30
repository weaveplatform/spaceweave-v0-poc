# Acceptance blob storage

Terraform for the real cloud storage that spaceweave's blob backends are tested against.
The emulators (MinIO, fake-gcs-server, Azurite) cover most behaviour on every run. Some things
only the real services do: compose preconditions, copy-source authorisation, signed URLs and
service limits. The manually dispatched `.github/workflows/cloud-conformance.yml` runs the
blob contract against the storage created here.

| Directory | Creates |
|---|---|
| `aws/` | An S3 bucket, GitHub's IAM OIDC provider (unless one is given) and the `spaceweave-conformance` role |
| `gcp/` | A GCS bucket, a workload identity pool and provider for GitHub, and the `spaceweave-conformance` service account |
| `azure/` | A resource group, a storage account and container with Shared Key off, and the `spaceweave-conformance` managed identity with a federated credential |
| `modules/<cloud>/storage/` | The hardened bucket each root calls: private, TLS only, encrypted, with cleanup rules for abandoned upload parts |

Each identity:

- trusts only this repository's `cloud-conformance` GitHub environment, matched exactly on
  GitHub's immutable subject (owner and repository IDs);
- has object rights on its own bucket and nothing else;
- needs no stored key, because the workflow exchanges its OIDC token for credentials.

Every bucket expires anything under `conformance/` after a day, in case a run stops before it
cleans up.

## Prerequisites

- Terraform 1.17.2 or later.
- Credentials for the cloud you apply, from your own login:
  - AWS: `aws login`
  - Google Cloud: `gcloud auth application-default login`
  - Azure: `az login`
- The `cloud-conformance` environment in the repository's GitHub settings.

## Apply

From one cloud's directory:

```bash
terraform init
terraform apply                                   # aws
terraform apply -var project_id=<project>         # gcp
terraform apply -var subscription_id=<guid>       # azure
```

State is local by default and ignored by git. Keep it somewhere safe, or add a `backend`
block, because it is what lets you destroy the resources later.

Then copy the outputs into the `cloud-conformance` environment:

```bash
terraform output github_variables                    # each key is a repository variable
terraform output -raw conformance_role_arn           # aws only: set as the CONFORMANCE_AWS_ROLE_ARN secret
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

`make terraform` runs `terraform fmt -check`, `validate` and the mocked `terraform test`
suites in every directory. The tests plan against mocked providers, so they need no cloud
credentials and create nothing.

## Tear down

```bash
terraform destroy
```

The buckets are created with `force_destroy`, so a destroy also removes any test data left in
them.
