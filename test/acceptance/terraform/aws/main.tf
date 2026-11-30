# The S3 bucket the real-cloud blob conformance tests run against, and the
# IAM role cloud-conformance.yml assumes through GitHub's OIDC token, so no
# workflow stores an AWS key.

locals {
  github_issuer = "token.actions.githubusercontent.com"
  subject       = "${var.github_subject_prefix}:environment:${var.github_environment}"
  oidc_provider = coalesce(var.github_oidc_provider_arn, one(aws_iam_openid_connect_provider.github[*].arn))
}

# AWS validates GitHub's certificate itself, so the provider carries no
# thumbprint.
resource "aws_iam_openid_connect_provider" "github" {
  count          = var.github_oidc_provider_arn == null ? 1 : 0
  url            = "https://${local.github_issuer}"
  client_id_list = ["sts.amazonaws.com"]
}

# The role has no policy of its own: the bucket policy grants it the
# bucket's objects, so its rights end with the bucket. The trust matches the
# audience and the one environment subject exactly (StringEquals, never
# StringLike); GitHub's immutable subject carries the owner and repository
# IDs, so a renamed or recreated repository of the same name cannot match.
resource "aws_iam_role" "conformance" {
  name                 = var.name
  path                 = "/spaceweave/"
  description          = "cloud-conformance.yml: the conformance bucket's objects only, granted by its bucket policy."
  max_session_duration = 3600
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid       = "GitHubEnvironment"
      Effect    = "Allow"
      Principal = { Federated = local.oidc_provider }
      Action    = "sts:AssumeRoleWithWebIdentity"
      Condition = {
        StringEquals = {
          "${local.github_issuer}:aud" = "sts.amazonaws.com"
          "${local.github_issuer}:sub" = local.subject
        }
      }
    }]
  })
}

resource "random_id" "suffix" {
  byte_length = 4
}

# force_destroy: the bucket holds only test data. Each run writes under its
# own conformance/<hex>/ prefix and deletes it; the expiry rule removes what
# an interrupted run leaves behind.
module "storage" {
  source = "../modules/aws/storage"

  name   = "${var.name}-${random_id.suffix.hex}"
  region = var.region
  principals = merge(
    { conformance = aws_iam_role.conformance.arn },
    { for i, arn in var.local_tester_role_arns : "tester-${i}" => arn },
  )
  expiring_prefixes = { "conformance/" = 1 }
  force_destroy     = true
}
