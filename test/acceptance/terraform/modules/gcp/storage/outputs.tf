output "bucket" {
  description = "The bucket's name, for blob.gcs.bucket."
  value       = google_storage_bucket.blobs.name
}
