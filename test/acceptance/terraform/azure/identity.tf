# The acceptance environment's resource group and its one CI identity: the
# managed identity acceptance-cloud.yml signs in as through GitHub's OIDC
# token, so no workflow stores a secret. It has no role of its own; each
# component grants it its own resources (the storage account, for one), so
# its rights end with them. A role assignment is also what lets azure/login
# see the subscription.

data "azurerm_client_config" "current" {}

locals {
  subject = "${var.github_subject_prefix}:environment:${var.github_environment}"
}

resource "azurerm_resource_group" "acceptance" {
  name     = var.resource_group
  location = var.location
  tags = {
    managed-by = "spaceweave-acceptance-terraform"
  }
}

resource "azurerm_user_assigned_identity" "acceptance" {
  name                = var.resource_group
  resource_group_name = azurerm_resource_group.acceptance.name
  location            = azurerm_resource_group.acceptance.location
}

# Matched exactly: Azure allows no wildcard in a federated credential, and
# GitHub's immutable subject carries the owner and repository IDs.
resource "azurerm_federated_identity_credential" "github" {
  name                      = "github-${var.github_environment}"
  user_assigned_identity_id = azurerm_user_assigned_identity.acceptance.id
  audience                  = ["api://AzureADTokenExchange"]
  issuer                    = "https://token.actions.githubusercontent.com"
  subject                   = local.subject
}

locals {
  # Every principal a component grants its resources to.
  principals = merge(
    {
      acceptance = {
        principal_id   = azurerm_user_assigned_identity.acceptance.principal_id
        principal_type = "ServicePrincipal"
      }
    },
    { for i, id in var.local_tester_object_ids : "tester-${i}" => { principal_id = id } },
  )
}
