output "github_variables" {
  description = "Repository variables cloud-conformance.yml reads, by name."
  value = {
    CONFORMANCE_AZURE_ACCOUNT         = module.storage.account
    CONFORMANCE_AZURE_CONTAINER       = module.storage.container
    CONFORMANCE_AZURE_CLIENT_ID       = azurerm_user_assigned_identity.conformance.client_id
    CONFORMANCE_AZURE_TENANT_ID       = data.azurerm_client_config.current.tenant_id
    CONFORMANCE_AZURE_SUBSCRIPTION_ID = var.subscription_id
  }
}

output "spaceweave_config" {
  description = "The blob section of spaceweave.yaml for this account. The store authenticates with DefaultAzureCredential (Entra ID); the account allows no Shared Key."
  value = yamlencode({
    blob = {
      backend = "azure"
      azure = {
        account    = module.storage.account
        container  = module.storage.container
        credential = "default"
      }
    }
  })
}
