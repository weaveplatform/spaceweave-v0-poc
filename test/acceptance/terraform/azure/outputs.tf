output "github_variables" {
  description = "Variables for the acceptance GitHub environment, by name."
  value = {
    ACCEPTANCE_AZURE_ACCOUNT         = module.storage.account
    ACCEPTANCE_AZURE_CONTAINER       = module.storage.container
    ACCEPTANCE_AZURE_CLIENT_ID       = azurerm_user_assigned_identity.acceptance.client_id
    ACCEPTANCE_AZURE_TENANT_ID       = data.azurerm_client_config.current.tenant_id
    ACCEPTANCE_AZURE_SUBSCRIPTION_ID = var.subscription_id
  }
}

output "spaceweave_config" {
  description = "The blob section of spaceweave.yaml for the acceptance account. The store authenticates with DefaultAzureCredential (Entra ID); the account allows no Shared Key."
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
