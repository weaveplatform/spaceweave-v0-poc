# The storage account the real-cloud blob conformance tests run against, and
# the managed identity cloud-conformance.yml signs in as through GitHub's
# OIDC token, so no workflow stores a secret.

data "azurerm_client_config" "current" {}

locals {
  subject = "${var.github_subject_prefix}:environment:${var.github_environment}"
}

resource "azurerm_resource_group" "conformance" {
  name     = var.resource_group
  location = var.location
  tags = {
    managed-by = "spaceweave-acceptance-terraform"
  }
}

# Blob data rights on the conformance account only, granted by the storage
# module. The role assignment there is also what lets azure/login see the
# subscription.
resource "azurerm_user_assigned_identity" "conformance" {
  name                = "spaceweave-conformance"
  resource_group_name = azurerm_resource_group.conformance.name
  location            = azurerm_resource_group.conformance.location
}

# Matched exactly: Azure allows no wildcard in a federated credential, and
# GitHub's immutable subject carries the owner and repository IDs.
resource "azurerm_federated_identity_credential" "github" {
  name                      = "github-${var.github_environment}"
  user_assigned_identity_id = azurerm_user_assigned_identity.conformance.id
  audience                  = ["api://AzureADTokenExchange"]
  issuer                    = "https://token.actions.githubusercontent.com"
  subject                   = local.subject
}

resource "random_id" "suffix" {
  byte_length = 4
}

# Each run writes under its own conformance/<hex>/ prefix and deletes it;
# the expiry rule removes what an interrupted run leaves behind.
module "storage" {
  source = "../modules/azure/storage"

  account_name        = "${var.account_prefix}${random_id.suffix.hex}"
  resource_group_name = azurerm_resource_group.conformance.name
  location            = azurerm_resource_group.conformance.location
  principals = merge(
    {
      conformance = {
        principal_id   = azurerm_user_assigned_identity.conformance.principal_id
        principal_type = "ServicePrincipal"
      }
    },
    { for i, id in var.local_tester_object_ids : "tester-${i}" => { principal_id = id } },
  )
  expiring_prefixes = { "conformance/" = 1 }
}
