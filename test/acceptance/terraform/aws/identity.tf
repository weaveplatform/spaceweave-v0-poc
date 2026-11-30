# The acceptance environment's one CI identity: the IAM role acceptance-cloud.yml
# assumes through GitHub's OIDC token, so no workflow stores an AWS key. It
# has no policy of its own; each component grants it its own resources (the
# storage bucket's policy, for one), so its rights end with them.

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

# The trust matches the audience and the one environment subject exactly
# (StringEquals, never StringLike). GitHub's immutable subject carries the
# owner and repository IDs, so a renamed or recreated repository of the same
# name cannot match.
resource "aws_iam_role" "acceptance" {
  name                 = var.name
  path                 = "/spaceweave/"
  description          = "acceptance-cloud.yml; rights granted by each acceptance component on its own resources."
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

locals {
  # Every role a component grants its resources to.
  principals = merge(
    { acceptance = aws_iam_role.acceptance.arn },
    { for i, arn in var.local_tester_role_arns : "tester-${i}" => arn },
  )
}
