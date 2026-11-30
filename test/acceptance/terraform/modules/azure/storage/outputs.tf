output "id" {
  description = "The storage account's resource ID."
  value       = azurerm_storage_account.blobs.id
}

output "account" {
  description = "The storage account's name, for blob.azure.account."
  value       = azurerm_storage_account.blobs.name
}

output "container" {
  description = "The container's name, for blob.azure.container."
  value       = azurerm_storage_container.blobs.name
}
