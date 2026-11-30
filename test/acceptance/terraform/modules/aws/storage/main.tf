# One private S3 bucket for spaceweave's s3 blob backend, and a bucket policy
# granting the roles in var.principals its objects. It holds no provider
# block; every resource names its region, so one provider configuration
# serves buckets in any region.

locals {
  # Normalised as the s3 backend normalises blob.s3.prefix, so the lifecycle
  # rule matches the keys it writes.
  trimmed      = trimprefix(var.store_prefix, "/")
  store_prefix = local.trimmed == "" || endswith(local.trimmed, "/") ? local.trimmed : "${local.trimmed}/"
  bucket_arn   = "arn:aws:s3:::${aws_s3_bucket.blobs.bucket}"
}

# No access logging (server access logs need a second bucket; CloudTrail
# records the management calls) and no versioning: blobs are
# content-addressed and never rewritten, and versioning would keep every
# deleted upload part.
resource "aws_s3_bucket" "blobs" {
  region        = var.region
  bucket        = var.name
  force_destroy = var.force_destroy
  tags          = var.tags
}

resource "aws_s3_bucket_ownership_controls" "blobs" {
  region = var.region
  bucket = aws_s3_bucket.blobs.id
  rule {
    object_ownership = "BucketOwnerEnforced"
  }
}

resource "aws_s3_bucket_public_access_block" "blobs" {
  region                  = var.region
  bucket                  = aws_s3_bucket.blobs.id
  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

# S3-managed keys: a KMS key would add a monthly fee and a key policy for no
# gain on test data.
resource "aws_s3_bucket_server_side_encryption_configuration" "blobs" {
  region = var.region
  bucket = aws_s3_bucket.blobs.id
  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm = "AES256"
    }
  }
}

# Backstops for runs that stop before cleaning up: abandoned upload parts,
# multipart uploads (S3 bills their parts until they are aborted) and the
# caller's expiring prefixes. The tests address the rules by position, so
# keep this order.
resource "aws_s3_bucket_lifecycle_configuration" "blobs" {
  region = var.region
  bucket = aws_s3_bucket.blobs.id

  rule {
    id     = "abandoned-upload-parts"
    status = "Enabled"
    filter {
      prefix = "${local.store_prefix}_uploads/"
    }
    expiration {
      days = 2
    }
  }

  rule {
    id     = "abort-incomplete-multipart-uploads"
    status = "Enabled"
    filter {}
    abort_incomplete_multipart_upload {
      days_after_initiation = 1
    }
  }

  dynamic "rule" {
    for_each = var.expiring_prefixes
    content {
      id     = "expire-${rule.key}"
      status = "Enabled"
      filter {
        prefix = rule.key
      }
      expiration {
        days = rule.value
      }
    }
  }
}

# The principals get the bucket's objects through the bucket policy, so
# their rights end with the bucket. Within one account a bucket policy alone
# grants access. The actions are exactly those the s3 backend calls.
resource "aws_s3_bucket_policy" "blobs" {
  region = var.region
  bucket = aws_s3_bucket.blobs.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Sid       = "TLSOnly"
        Effect    = "Deny"
        Principal = "*"
        Action    = "s3:*"
        Resource  = [local.bucket_arn, "${local.bucket_arn}/*"]
        Condition = { Bool = { "aws:SecureTransport" = "false" } }
      },
      {
        Sid       = "AppObjects"
        Effect    = "Allow"
        Principal = { AWS = values(var.principals) }
        Action = [
          "s3:AbortMultipartUpload", "s3:DeleteObject", "s3:GetObject", "s3:ListMultipartUploadParts",
          "s3:PutObject",
        ]
        Resource = "${local.bucket_arn}/*"
      },
      {
        Sid       = "AppListing"
        Effect    = "Allow"
        Principal = { AWS = values(var.principals) }
        Action    = ["s3:ListBucket", "s3:ListBucketMultipartUploads"]
        Resource  = local.bucket_arn
      },
    ]
  })
  # S3 refuses a policy naming a principal while the public access block is
  # still being written.
  depends_on = [aws_s3_bucket_public_access_block.blobs]
}
