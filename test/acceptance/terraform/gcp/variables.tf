variable "project_id" {
  description = "The Google Cloud project that holds the conformance bucket and identity."
  type        = string
}

variable "location" {
  description = "Location of the conformance bucket."
  type        = string
  default     = "europe-west2"
}

variable "name" {
  description = "Start of the bucket name, which is <name>-<8 hex>, and the service account ID."
  type        = string
  default     = "spaceweave-conformance"

  # A service account ID is 6 to 30 characters.
  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{4,28}[a-z0-9]$", var.name))
    error_message = "name must be 6 to 30 lowercase letters, digits and hyphens, starting with a letter."
  }
}

variable "github_subject_prefix" {
  description = "This repository's OIDC subject prefix, in GitHub's immutable form (owner and repository with their IDs). Read it with `gh api repos/{owner}/{repo}/actions/oidc/customization/sub --jq .sub_claim_prefix`."
  type        = string
  default     = "repo:weaveplatform@336817058/spaceweave-v0-poc@1456470551"
}

variable "github_environment" {
  description = "GitHub environment whose jobs may act as the conformance service account (cloud-conformance.yml runs in it)."
  type        = string
  default     = "cloud-conformance"
}

variable "workload_identity_pool_id" {
  description = "ID of the workload identity pool to create. A deleted pool's ID stays reserved for 30 days, so change it if a pool of this ID was deleted recently."
  type        = string
  default     = "spaceweave-github"
}

variable "local_testers" {
  description = "IAM members (for example user:you@example.com) that may impersonate the conformance service account, to run the real-GCS tests from their own login without a key."
  type        = list(string)
  default     = []

  validation {
    condition     = alltrue([for m in var.local_testers : can(regex("^(user|group|serviceAccount):", m))])
    error_message = "each local tester must be an IAM member such as user:you@example.com."
  }
}
