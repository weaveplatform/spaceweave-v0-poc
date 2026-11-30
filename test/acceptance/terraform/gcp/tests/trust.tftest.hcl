# The workload identity trust and the bucket's grant, checked on a plan
# against a mocked provider: no credentials and no calls to Google Cloud.

mock_provider "google" {}
mock_provider "random" {}

variables {
  project_id = "example-project"
}

# A mocked provider leaves computed names unknown at plan, so the pool and
# service account get the values Google would return.
override_resource {
  target          = google_iam_workload_identity_pool.github
  override_during = plan
  values = {
    name = "projects/123456789/locations/global/workloadIdentityPools/spaceweave-github"
  }
}

override_resource {
  target          = google_service_account.acceptance
  override_during = plan
  values = {
    name  = "projects/example-project/serviceAccounts/spaceweave-acceptance@example-project.iam.gserviceaccount.com"
    email = "spaceweave-acceptance@example-project.iam.gserviceaccount.com"
  }
}

override_resource {
  target          = random_id.blobs
  override_during = plan
  values = {
    hex = "0a1b2c3d"
  }
}

run "the_provider_admits_the_environment_subject_only" {
  command = plan

  assert {
    condition     = google_iam_workload_identity_pool_provider.github.attribute_condition == "assertion.sub == 'repo:weaveplatform@336817058/spaceweave-v0-poc@1456470551:environment:acceptance'"
    error_message = "the provider must admit the acceptance environment of this repository only, matched exactly"
  }

  assert {
    condition     = one(google_iam_workload_identity_pool_provider.github.oidc).issuer_uri == "https://token.actions.githubusercontent.com"
    error_message = "the provider must trust GitHub's OIDC issuer"
  }
}

run "only_that_subject_may_act_as_the_service_account" {
  command = plan

  assert {
    condition = (
      google_service_account_iam_member.github.role == "roles/iam.workloadIdentityUser" &&
      google_service_account_iam_member.github.member == "principal://iam.googleapis.com/projects/123456789/locations/global/workloadIdentityPools/spaceweave-github/subject/repo:weaveplatform@336817058/spaceweave-v0-poc@1456470551:environment:acceptance"
    )
    error_message = "workload identity use must go to the one subject, not the whole pool"
  }
}

run "the_service_account_signs_as_itself" {
  command = plan

  assert {
    condition = (
      google_service_account_iam_member.signs_as_itself.role == "roles/iam.serviceAccountTokenCreator" &&
      google_service_account_iam_member.signs_as_itself.member == "serviceAccount:spaceweave-acceptance@example-project.iam.gserviceaccount.com"
    )
    error_message = "the service account needs Token Creator on itself to sign URLs through signBlob"
  }
}

run "the_workflow_signs_as_the_service_account" {
  command = plan

  assert {
    condition     = output.github_variables.ACCEPTANCE_GCP_SERVICE_ACCOUNT == "spaceweave-acceptance@example-project.iam.gserviceaccount.com"
    error_message = "the workflow must sign as the service account the bucket is granted to"
  }
}

run "local_testers_may_impersonate" {
  command = plan

  variables {
    local_testers = ["user:developer@example.com"]
  }

  assert {
    condition     = google_service_account_iam_member.local_testers["user:developer@example.com"].role == "roles/iam.serviceAccountTokenCreator"
    error_message = "a local tester must be able to impersonate the service account"
  }
}

run "a_local_tester_without_a_member_type_is_refused" {
  command = plan

  variables {
    local_testers = ["developer@example.com"]
  }

  expect_failures = [var.local_testers]
}

run "the_bucket_is_named_for_the_environment" {
  command = plan

  assert {
    condition     = module.storage.bucket == "spaceweave-acceptance-blobs-0a1b2c3d"
    error_message = "the bucket must be named <name>-blobs-<8 hex>"
  }
}
