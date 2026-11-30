output "github_variables" {
  description = "Repository variables cloud-conformance.yml reads, by name."
  value = {
    CONFORMANCE_S3_BUCKET  = module.storage.bucket
    CONFORMANCE_AWS_REGION = var.region
  }
}

output "conformance_role_arn" {
  description = "Set as the CONFORMANCE_AWS_ROLE_ARN secret: the ARN carries the account ID, which the workflow logs should not show."
  value       = aws_iam_role.conformance.arn
  sensitive   = true
}

output "spaceweave_config" {
  description = "The blob section of spaceweave.yaml for this bucket. The store authenticates through the AWS SDK chain."
  value = yamlencode({
    blob = {
      backend = "s3"
      s3      = { bucket = module.storage.bucket, region = var.region }
    }
  })
}
