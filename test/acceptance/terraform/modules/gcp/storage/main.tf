# One private GCS bucket for spaceweave's gcs blob backend, with object
# rights on it for the service accounts in var.principals. It holds no
# provider block, so the caller's google provider and project apply.

locals {
  # Normalised as the gcs backend normalises blob.gcs.prefix, so the
  # lifecycle rule matches the objects it writes.
  trimmed      = trimprefix(var.store_prefix, "/")
  store_prefix = local.trimmed == "" || endswith(local.trimmed, "/") ? local.trimmed : "${local.trimmed}/"
}

# Google-managed encryption keys and no versioning: blobs are
# content-addressed and never rewritten, and versioning would keep every
# deleted upload part.
resource "google_storage_bucket" "blobs" {
  name                        = var.name
  location                    = upper(var.location)
  storage_class               = "STANDARD"
  uniform_bucket_level_access = true
  public_access_prevention    = "enforced"
  force_destroy               = var.force_destroy
  labels                      = var.labels

  # The backend composes temporary part objects and then deletes them. With
  # soft delete on, every deleted part would be billed for the whole
  # retention period.
  soft_delete_policy {
    retention_duration_seconds = 0
  }

  # A backstop for runs that stop before cleaning up: abandoned upload
  # parts. The tests address the rules by position, so keep this order.
  lifecycle_rule {
    condition {
      age            = 2
      matches_prefix = ["${local.store_prefix}_uploads/"]
    }
    action {
      type = "Delete"
    }
  }

  dynamic "lifecycle_rule" {
    for_each = var.expiring_prefixes
    content {
      condition {
        age            = lifecycle_rule.value
        matches_prefix = [lifecycle_rule.key]
      }
      action {
        type = "Delete"
      }
    }
  }
}

# Object admin on this bucket only: the backend creates, lists, reads,
# composes and deletes objects, the temporary parts included, and needs
# nothing on the bucket itself.
resource "google_storage_bucket_iam_member" "app" {
  for_each = var.principals
  bucket   = google_storage_bucket.blobs.name
  role     = "roles/storage.objectAdmin"
  member   = "serviceAccount:${each.value}"
}
