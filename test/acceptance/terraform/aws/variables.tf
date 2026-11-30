variable "region" {
  description = "Region of the acceptance environment's resources (ACCEPTANCE_AWS_REGION)."
  type        = string
  default     = "eu-west-2"
}

variable "name" {
  description = "Name of the acceptance environment: the IAM role's name, and the start of every resource name, <name>-<component>-<8 hex>."
  type        = string
  default     = "spaceweave-acceptance"

  # The longest resource name is the bucket, <name>-blobs-<8 hex>, within
  # S3's 63 characters.
  validation {
    condition     = can(regex("^[a-z0-9][a-z0-9-]{0,47}$", var.name))
    error_message = "name must be 1 to 48 lowercase letters, digits and hyphens, starting with a letter or digit."
  }
}

variable "github_subject_prefix" {
  description = "This repository's OIDC subject prefix, in GitHub's immutable form (owner and repository with their IDs). Read it with `gh api repos/{owner}/{repo}/actions/oidc/customization/sub --jq .sub_claim_prefix`."
  type        = string
  default     = "repo:weaveplatform@336817058/spaceweave-v0-poc@1456470551"
}

variable "github_environment" {
  description = "GitHub environment whose jobs may assume the acceptance role (acceptance-cloud.yml runs in it)."
  type        = string
  default     = "acceptance"
}

variable "github_oidc_provider_arn" {
  description = "ARN of an existing IAM OIDC provider for token.actions.githubusercontent.com. An account holds at most one per URL, so set this when another stack already created it; null creates one here."
  type        = string
  default     = null
}

variable "local_tester_role_arns" {
  description = "Further IAM roles that get the acceptance resources, so a developer can run the real-cloud tests from their own session."
  type        = list(string)
  default     = []
}
