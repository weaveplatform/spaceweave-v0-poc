output "bucket" {
  description = "The bucket's name, for blob.s3.bucket."
  value       = aws_s3_bucket.blobs.bucket
}

output "arn" {
  description = "The bucket's ARN."
  value       = local.bucket_arn
}

output "region" {
  description = "The bucket's region, for blob.s3.region."
  value       = var.region
}

output "policy" {
  description = "The bucket policy's JSON, for a caller to check what it composed."
  value       = aws_s3_bucket_policy.blobs.policy
}
