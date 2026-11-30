# The GCS bucket the real-cloud blob conformance tests run against, and the
# service account cloud-conformance.yml acts as through Workload Identity
# Federation, so no workflow stores a key.

locals {
  subject = "${var.github_subject_prefix}:environment:${var.github_environment}"
}

# Destroy leaves the APIs on: disabling one would break anything else in the
# project that uses it.
resource "google_project_service" "this" {
  for_each = toset([
    "iam.googleapis.com",
    "iamcredentials.googleapis.com",
    "storage.googleapis.com",
    "sts.googleapis.com",
  ])
  service            = each.value
  disable_on_destroy = false
}

resource "google_iam_workload_identity_pool" "github" {
  workload_identity_pool_id = var.workload_identity_pool_id
  display_name              = "GitHub Actions"
  description               = "spaceweave workflows, by GitHub environment."
  depends_on                = [google_project_service.this]
}

# The condition admits only the conformance environment's subject, matched
# exactly: GitHub's immutable subject carries the owner and repository IDs,
# so a renamed or recreated repository of the same name cannot match.
resource "google_iam_workload_identity_pool_provider" "github" {
  workload_identity_pool_id          = google_iam_workload_identity_pool.github.workload_identity_pool_id
  workload_identity_pool_provider_id = "spaceweave"
  display_name                       = "spaceweave"
  attribute_mapping = {
    "google.subject"          = "assertion.sub"
    "attribute.repository_id" = "assertion.repository_id"
    "attribute.environment"   = "assertion.environment"
  }
  attribute_condition = "assertion.sub == '${local.subject}'"
  oidc {
    issuer_uri = "https://token.actions.githubusercontent.com"
  }
}

# Object rights on the conformance bucket only, granted by the storage
# module on that bucket.
resource "google_service_account" "conformance" {
  account_id   = var.name
  display_name = "spaceweave conformance"
  description  = "cloud-conformance.yml: object rights on the conformance bucket only."
  depends_on   = [google_project_service.this]
}

resource "google_service_account_iam_member" "github" {
  service_account_id = google_service_account.conformance.name
  role               = "roles/iam.workloadIdentityUser"
  member             = "principal://iam.googleapis.com/${google_iam_workload_identity_pool.github.name}/subject/${local.subject}"
}

# The gcs backend signs download URLs through IAM signBlob as the account it
# runs as, which needs Token Creator on itself.
resource "google_service_account_iam_member" "signs_as_itself" {
  service_account_id = google_service_account.conformance.name
  role               = "roles/iam.serviceAccountTokenCreator"
  member             = "serviceAccount:${google_service_account.conformance.email}"
}

resource "google_service_account_iam_member" "local_testers" {
  for_each           = toset(var.local_testers)
  service_account_id = google_service_account.conformance.name
  role               = "roles/iam.serviceAccountTokenCreator"
  member             = each.value
}

resource "random_id" "suffix" {
  byte_length = 4
}

# force_destroy: the bucket holds only test data. Each run writes under its
# own conformance/<hex>/ prefix and deletes it; the expiry rule removes what
# an interrupted run leaves behind.
module "storage" {
  source = "../modules/gcp/storage"

  name              = "${var.name}-${random_id.suffix.hex}"
  location          = var.location
  principals        = { conformance = google_service_account.conformance.email }
  expiring_prefixes = { "conformance/" = 1 }
  force_destroy     = true
  depends_on        = [google_project_service.this]
}
