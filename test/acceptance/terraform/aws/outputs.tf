output "github_variables" {
  description = "Variables for the acceptance GitHub environment, by name."
  value = {
    ACCEPTANCE_AWS_REGION = var.region
    ACCEPTANCE_S3_BUCKET  = module.storage.bucket
  }
}

output "role_arn" {
  description = "Set as the ACCEPTANCE_AWS_ROLE_ARN secret: the ARN carries the account ID, which the workflow logs should not show."
  value       = aws_iam_role.acceptance.arn
  sensitive   = true
}

output "spaceweave_config" {
  description = "The blob section of spaceweave.yaml for the acceptance bucket. The store authenticates through the AWS SDK chain."
  value = yamlencode({
    blob = {
      backend = "s3"
      s3      = { bucket = module.storage.bucket, region = var.region }
    }
  })
}
