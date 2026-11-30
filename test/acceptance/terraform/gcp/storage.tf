# Storage component: the GCS bucket the gcs blob backend's real-cloud tests
# run against.

resource "random_id" "blobs" {
  byte_length = 4
}

# force_destroy: the bucket holds only test data. Each run writes under its
# own acceptance/<hex>/ prefix and deletes it; the expiry rule removes what
# an interrupted run leaves behind.
module "storage" {
  source = "../modules/gcp/storage"

  name              = "${var.name}-blobs-${random_id.blobs.hex}"
  location          = var.location
  principals        = { acceptance = google_service_account.acceptance.email }
  expiring_prefixes = { "acceptance/" = 1 }
  force_destroy     = true
  depends_on        = [google_project_service.this]
}
