# The federated credential and the account's grant, checked on a plan
# against a mocked provider: no credentials and no calls to Azure.

mock_provider "azurerm" {
  mock_data "azurerm_client_config" {
    defaults = {
      tenant_id = "00000000-0000-0000-0000-0000000000aa"
    }
  }
}
mock_provider "random" {}

variables {
  subscription_id = "00000000-0000-0000-0000-0000000000bb"
}

# A mocked provider leaves computed IDs unknown at plan, so the identity and
# the account name's suffix get the values Azure would return.
override_resource {
  target          = azurerm_user_assigned_identity.conformance
  override_during = plan
  values = {
    id           = "/subscriptions/00000000-0000-0000-0000-0000000000bb/resourceGroups/spaceweave-conformance/providers/Microsoft.ManagedIdentity/userAssignedIdentities/spaceweave-conformance"
    principal_id = "00000000-0000-0000-0000-000000000001"
    client_id    = "00000000-0000-0000-0000-000000000002"
  }
}

override_resource {
  target          = random_id.suffix
  override_during = plan
  values = {
    hex = "0a1b2c3d"
  }
}

run "the_credential_trusts_the_environment_subject_only" {
  command = plan

  assert {
    condition     = azurerm_federated_identity_credential.github.subject == "repo:weaveplatform@336817058/spaceweave-v0-poc@1456470551:environment:cloud-conformance"
    error_message = "the identity must trust the cloud-conformance environment of this repository only"
  }

  assert {
    condition = (
      azurerm_federated_identity_credential.github.issuer == "https://token.actions.githubusercontent.com" &&
      azurerm_federated_identity_credential.github.audience == tolist(["api://AzureADTokenExchange"])
    )
    error_message = "the credential must accept GitHub's issuer and Azure's token exchange audience only"
  }
}

run "the_workflow_gets_what_azure_login_needs" {
  command = plan

  assert {
    condition = (
      output.github_variables.CONFORMANCE_AZURE_CLIENT_ID == "00000000-0000-0000-0000-000000000002" &&
      output.github_variables.CONFORMANCE_AZURE_TENANT_ID == "00000000-0000-0000-0000-0000000000aa" &&
      output.github_variables.CONFORMANCE_AZURE_SUBSCRIPTION_ID == "00000000-0000-0000-0000-0000000000bb"
    )
    error_message = "the workflow variables must name the conformance identity, its tenant and the subscription"
  }

  assert {
    condition     = output.github_variables.CONFORMANCE_AZURE_ACCOUNT == "spaceweaveconf0a1b2c3d"
    error_message = "the account name must be <prefix><8 hex>"
  }
}

run "an_overlong_account_prefix_is_refused" {
  command = plan

  variables {
    account_prefix = "spaceweaveconformance"
  }

  expect_failures = [var.account_prefix]
}
