# One storage account and private container for spaceweave's azure blob
# backend, with Shared Key turned off and Storage Blob Data Contributor for
# the principals in var.principals. It holds no provider block, so the
# caller's azurerm provider and subscription apply.

locals {
  # Normalised as the azure backend normalises blob.azure.prefix, so the
  # management policy matches the blobs it writes.
  trimmed      = trimprefix(var.store_prefix, "/")
  store_prefix = local.trimmed == "" || endswith(local.trimmed, "/") ? local.trimmed : "${local.trimmed}/"
}

# The account takes connections from any network, because the test runners
# and the clients of its signed URLs have no fixed addresses. With Shared Key
# off, every request still needs an Entra ID token or a user delegation SAS.
# LRS and Microsoft-managed keys: test data needs neither geo-replication
# nor a Key Vault.
resource "azurerm_storage_account" "blobs" {
  name                     = var.account_name
  resource_group_name      = var.resource_group_name
  location                 = var.location
  account_kind             = "StorageV2"
  account_tier             = "Standard"
  account_replication_type = "LRS"
  min_tls_version          = "TLS1_2"

  https_traffic_only_enabled      = true
  allow_nested_items_to_be_public = false
  # Entra ID only: with no account keys, none can leak. The backend signs
  # read URLs with a user delegation key instead.
  shared_access_key_enabled       = false
  default_to_oauth_authentication = true

  tags = var.tags
}

resource "azurerm_storage_container" "blobs" {
  name                  = var.container
  storage_account_id    = azurerm_storage_account.blobs.id
  container_access_type = "private"
}

# Backstops for runs that stop before cleaning up: abandoned temporary blobs
# and the caller's expiring prefixes. Uncommitted blocks are not blobs;
# Azure discards them after seven days on its own. The tests address the
# rules by position, so keep this order.
resource "azurerm_storage_management_policy" "cleanup" {
  storage_account_id = azurerm_storage_account.blobs.id

  rule {
    name    = "abandoned-uploads"
    enabled = true
    filters {
      blob_types   = ["blockBlob"]
      prefix_match = ["${var.container}/${local.store_prefix}_uploads/"]
    }
    actions {
      base_blob {
        delete_after_days_since_modification_greater_than = 2
      }
    }
  }

  dynamic "rule" {
    for_each = var.expiring_prefixes
    content {
      # Rule names take letters, digits and hyphens only.
      name    = "expire-${trim(replace(rule.key, "/[^A-Za-z0-9]+/", "-"), "-")}"
      enabled = true
      filters {
        blob_types   = ["blockBlob"]
        prefix_match = ["${var.container}/${rule.key}"]
      }
      actions {
        base_blob {
          delete_after_days_since_modification_greater_than = rule.value
        }
      }
    }
  }
}

# Storage Blob Data Contributor covers reading, listing, writing and
# deleting blobs and generating user delegation keys for signed URLs, and
# nothing on the account itself.
resource "azurerm_role_assignment" "app" {
  for_each             = var.principals
  scope                = azurerm_storage_account.blobs.id
  role_definition_name = "Storage Blob Data Contributor"
  principal_id         = each.value.principal_id
  principal_type       = each.value.principal_type
}
