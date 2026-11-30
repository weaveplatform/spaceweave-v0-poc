variable "region" {
  description = "Region of the conformance bucket (CONFORMANCE_AWS_REGION)."
  type        = string
  default     = "eu-west-2"
}

variable "name" {
  description = "Start of the bucket name, which is <name>-<8 hex>, and the name of the conformance role."
  type        = string
  default     = "spaceweave-conformance"

  validation {
    condition     = can(regex("^[a-z0-9][a-z0-9-]{0,53}$", var.name))
    error_message = "name must be 1 to 54 lowercase letters, digits and hyphens, so <name>-<8 hex> fits S3's 63 characters."
  }
}

variable "github_subject_prefix" {
  description = "This repository's OIDC subject prefix, in GitHub's immutable form (owner and repository with their IDs). Read it with `gh api repos/{owner}/{repo}/actions/oidc/customization/sub --jq .sub_claim_prefix`."
  type        = string
  default     = "repo:weaveplatform@336817058/spaceweave-v0-poc@1456470551"
}

variable "github_environment" {
  description = "GitHub environment whose jobs may assume the conformance role (cloud-conformance.yml runs in it)."
  type        = string
  default     = "cloud-conformance"
}

variable "github_oidc_provider_arn" {
  description = "ARN of an existing IAM OIDC provider for token.actions.githubusercontent.com. An account holds at most one per URL, so set this when another stack already created it; null creates one here."
  type        = string
  default     = null
}

variable "local_tester_role_arns" {
  description = "Further IAM roles that get the bucket's objects, so a developer can run the real-S3 tests from their own session."
  type        = list(string)
  default     = []
}
