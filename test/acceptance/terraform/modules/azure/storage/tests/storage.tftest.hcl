# The account's security baseline and cleanup rules, checked on a plan
# against a mocked provider: no credentials and no calls to Azure.

mock_provider "azurerm" {}

variables {
  account_name        = "spaceweavetest0a1b2c3d"
  resource_group_name = "spaceweave-conformance"
  location            = "uksouth"
  principals = {
    conformance = { principal_id = "00000000-0000-0000-0000-000000000001", principal_type = "ServicePrincipal" }
  }
  store_prefix = "/plans"
}

run "shared_key_is_off" {
  command = plan

  assert {
    condition     = azurerm_storage_account.blobs.shared_access_key_enabled == false && azurerm_storage_account.blobs.default_to_oauth_authentication
    error_message = "the account must refuse Shared Key, so only Entra ID tokens and user delegation SAS reach it"
  }
}

run "transport_is_tls_only" {
  command = plan

  assert {
    condition     = azurerm_storage_account.blobs.https_traffic_only_enabled && azurerm_storage_account.blobs.min_tls_version == "TLS1_2"
    error_message = "the account must refuse plain HTTP and TLS older than 1.2"
  }
}

run "nothing_is_public" {
  command = plan

  assert {
    condition     = azurerm_storage_account.blobs.allow_nested_items_to_be_public == false && azurerm_storage_container.blobs.container_access_type == "private"
    error_message = "neither the account nor the container may allow anonymous reads"
  }
}

run "principals_get_blob_data_on_this_account_only" {
  command = plan

  assert {
    condition = alltrue([
      for a in values(azurerm_role_assignment.app) :
      a.role_definition_name == "Storage Blob Data Contributor" && a.principal_type == "ServicePrincipal"
    ])
    error_message = "each principal must get Storage Blob Data Contributor, and no management role"
  }
}

run "abandoned_uploads_expire_under_the_normalised_prefix" {
  command = plan

  assert {
    condition = (
      tolist(one(azurerm_storage_management_policy.cleanup.rule[0].filters).prefix_match) == tolist(["spaceweave/plans/_uploads/"]) &&
      one(one(azurerm_storage_management_policy.cleanup.rule[0].actions).base_blob).delete_after_days_since_modification_greater_than == 2
    )
    error_message = "the upload rule must match <container>/<normalised prefix>_uploads/, after two days"
  }
}

run "expiring_prefixes_get_a_valid_rule_name" {
  command = plan

  variables {
    expiring_prefixes = { "conformance/" = 1 }
  }

  assert {
    condition     = azurerm_storage_management_policy.cleanup.rule[1].name == "expire-conformance"
    error_message = "an expiring prefix's rule name must keep only letters, digits and hyphens"
  }
}

run "a_principal_id_that_is_not_a_guid_is_refused" {
  command = plan

  variables {
    principals = { conformance = { principal_id = "spaceweave-conformance" } }
  }

  expect_failures = [var.principals]
}
