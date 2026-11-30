terraform {
  required_version = ">= 1.17.2"
  required_providers {
    azurerm = {
      source  = "hashicorp/azurerm"
      version = "~> 5.15"
    }
    random = {
      source  = "hashicorp/random"
      version = "~> 3.9.1"
    }
  }
}

# Credentials are your Azure CLI login (`az login`). The subscription is
# pinned here rather than taken from the CLI's active one, so a login that
# points elsewhere cannot create anything there.
provider "azurerm" {
  features {}
  subscription_id = var.subscription_id
  # The storage account allows no Shared Key, so the provider reaches its
  # data plane with Entra ID too.
  storage_use_azuread = true
  # Register only the namespaces this root uses, rather than the provider's
  # default set, which needs subscription-wide registration rights.
  resource_provider_registrations = "none"
  resource_providers_to_register  = ["Microsoft.ManagedIdentity", "Microsoft.Storage"]
}
