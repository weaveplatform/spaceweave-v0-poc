variable "subscription_id" {
  description = "The Azure subscription that holds the acceptance environment (ACCEPTANCE_AZURE_SUBSCRIPTION_ID)."
  type        = string

  validation {
    condition     = can(regex("^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$", var.subscription_id))
    error_message = "subscription_id must be a subscription ID (a GUID)."
  }
}

variable "location" {
  description = "Region of the acceptance environment's resources."
  type        = string
  default     = "uksouth"
}

variable "resource_group" {
  description = "Name of the resource group to create; everything here lives in it."
  type        = string
  default     = "spaceweave-acceptance"
}

variable "account_prefix" {
  description = "Start of the storage account name, which is <prefix><8 hex>: 3 to 24 lowercase letters and digits in all, so it cannot carry the component the way other names do."
  type        = string
  default     = "spaceweaveacc"

  validation {
    condition     = can(regex("^[a-z0-9]{1,16}$", var.account_prefix))
    error_message = "account_prefix must be 1 to 16 lowercase letters and digits, so <prefix><8 hex> fits 24 characters."
  }
}

variable "github_subject_prefix" {
  description = "This repository's OIDC subject prefix, in GitHub's immutable form (owner and repository with their IDs). Read it with `gh api repos/{owner}/{repo}/actions/oidc/customization/sub --jq .sub_claim_prefix`."
  type        = string
  default     = "repo:weaveplatform@336817058/spaceweave-v0-poc@1456470551"
}

variable "github_environment" {
  description = "GitHub environment whose jobs may sign in as the acceptance identity (acceptance-cloud.yml runs in it)."
  type        = string
  default     = "acceptance"
}

variable "local_tester_object_ids" {
  description = "Entra ID object IDs of users or groups that get blob data access too, so a developer can run the real-cloud tests from their own `az login`."
  type        = list(string)
  default     = []
}
