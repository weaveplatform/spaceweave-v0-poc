# Storage component: the storage account and container the azure blob
# backend's real-cloud tests run against.

resource "random_id" "blobs" {
  byte_length = 4
}

# Each run writes under its own acceptance/<hex>/ prefix and deletes it;
# the expiry rule removes what an interrupted run leaves behind.
module "storage" {
  source = "../modules/azure/storage"

  account_name        = "${var.account_prefix}${random_id.blobs.hex}"
  resource_group_name = azurerm_resource_group.acceptance.name
  location            = azurerm_resource_group.acceptance.location
  principals          = local.principals
  expiring_prefixes   = { "acceptance/" = 1 }
}
