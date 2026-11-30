# The acceptance environment's one CI identity: the service account
# acceptance-cloud.yml acts as through Workload Identity Federation, so no
# workflow stores a key. It has no project role; each component grants it
# its own resources (the storage bucket, for one), so its rights end with
# them.

locals {
  subject = "${var.github_subject_prefix}:environment:${var.github_environment}"
}

# Destroy leaves the APIs on: disabling one would break anything else in the
# project that uses it. A component that needs another API adds it here.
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

# The condition admits only the acceptance environment's subject, matched
# exactly: GitHub's immutable subject carries the owner and repository IDs,
# so a renamed or recreated repository of the same name cannot match.
resource "google_iam_workload_identity_pool_provider" "github" {
  workload_identity_pool_id          = google_iam_workload_identity_pool.github.workload_identity_pool_id
  workload_identity_pool_provider_id = var.github_environment
  display_name                       = "spaceweave ${var.github_environment}"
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

resource "google_service_account" "acceptance" {
  account_id   = var.name
  display_name = "spaceweave acceptance"
  description  = "acceptance-cloud.yml; rights granted by each acceptance component on its own resources."
  depends_on   = [google_project_service.this]
}

resource "google_service_account_iam_member" "github" {
  service_account_id = google_service_account.acceptance.name
  role               = "roles/iam.workloadIdentityUser"
  member             = "principal://iam.googleapis.com/${google_iam_workload_identity_pool.github.name}/subject/${local.subject}"
}

# The gcs blob backend signs download URLs through IAM signBlob as the
# account it runs as, which needs Token Creator on itself.
resource "google_service_account_iam_member" "signs_as_itself" {
  service_account_id = google_service_account.acceptance.name
  role               = "roles/iam.serviceAccountTokenCreator"
  member             = "serviceAccount:${google_service_account.acceptance.email}"
}

resource "google_service_account_iam_member" "local_testers" {
  for_each           = toset(var.local_testers)
  service_account_id = google_service_account.acceptance.name
  role               = "roles/iam.serviceAccountTokenCreator"
  member             = each.value
}
