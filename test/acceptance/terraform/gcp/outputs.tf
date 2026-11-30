output "github_variables" {
  description = "Variables for the acceptance GitHub environment, by name."
  value = {
    ACCEPTANCE_GCP_SERVICE_ACCOUNT = google_service_account.acceptance.email
    ACCEPTANCE_GCP_WIF_PROVIDER    = google_iam_workload_identity_pool_provider.github.name
    ACCEPTANCE_GCS_BUCKET          = module.storage.bucket
  }
}

output "spaceweave_config" {
  description = "The blob section of spaceweave.yaml for the acceptance bucket. The store authenticates with Application Default Credentials and signs as the service account."
  value = yamlencode({
    blob = {
      backend = "gcs"
      gcs = {
        bucket           = module.storage.bucket
        google_access_id = google_service_account.acceptance.email
      }
    }
  })
}
