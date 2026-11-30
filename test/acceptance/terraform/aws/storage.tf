# Storage component: the S3 bucket the s3 blob backend's real-cloud tests
# run against.

resource "random_id" "blobs" {
  byte_length = 4
}

# force_destroy: the bucket holds only test data. Each run writes under its
# own acceptance/<hex>/ prefix and deletes it; the expiry rule removes what
# an interrupted run leaves behind.
module "storage" {
  source = "../modules/aws/storage"

  name              = "${var.name}-blobs-${random_id.blobs.hex}"
  region            = var.region
  principals        = local.principals
  expiring_prefixes = { "acceptance/" = 1 }
  force_destroy     = true
}
