# The bucket's security baseline and cleanup rules, checked on a plan against
# a mocked provider: no credentials and no calls to Google Cloud.

mock_provider "google" {}

variables {
  name     = "spaceweave-test-0a1b2c3d"
  location = "europe-west2"
  principals = {
    conformance = "spaceweave-conformance@example-project.iam.gserviceaccount.com"
  }
  store_prefix = "/plans"
}

run "public_access_is_prevented" {
  command = plan

  assert {
    condition     = google_storage_bucket.blobs.public_access_prevention == "enforced"
    error_message = "the bucket must enforce public access prevention"
  }

  assert {
    condition     = google_storage_bucket.blobs.uniform_bucket_level_access
    error_message = "the bucket must use uniform bucket-level access, so IAM alone decides access"
  }
}

run "soft_delete_is_off" {
  command = plan

  assert {
    condition     = one(google_storage_bucket.blobs.soft_delete_policy).retention_duration_seconds == 0
    error_message = "soft delete must be off, or every composed-and-deleted upload part is billed for the retention period"
  }
}

run "principals_get_object_admin_on_this_bucket_only" {
  command = plan

  assert {
    condition = alltrue([
      for m in values(google_storage_bucket_iam_member.app) :
      m.role == "roles/storage.objectAdmin" && m.bucket == "spaceweave-test-0a1b2c3d"
    ])
    error_message = "each principal must get objectAdmin on this bucket, and nothing wider"
  }

  assert {
    condition     = google_storage_bucket_iam_member.app["conformance"].member == "serviceAccount:spaceweave-conformance@example-project.iam.gserviceaccount.com"
    error_message = "the grant must name the service account given"
  }
}

run "abandoned_uploads_expire_under_the_normalised_prefix" {
  command = plan

  assert {
    condition = (
      tolist(one(google_storage_bucket.blobs.lifecycle_rule[0].condition).matches_prefix) == tolist(["plans/_uploads/"]) &&
      one(google_storage_bucket.blobs.lifecycle_rule[0].condition).age == 2
    )
    error_message = "the upload-part rule must match the prefix as the backend normalises it, after two days"
  }
}

run "expiring_prefixes_get_a_rule_each" {
  command = plan

  variables {
    expiring_prefixes = { "conformance/" = 1 }
  }

  assert {
    condition     = tolist(one(google_storage_bucket.blobs.lifecycle_rule[1].condition).matches_prefix) == tolist(["conformance/"])
    error_message = "each expiring prefix must get its own delete rule"
  }
}

run "a_principal_that_is_not_a_service_account_is_refused" {
  command = plan

  variables {
    principals = { conformance = "someone@example.com" }
  }

  expect_failures = [var.principals]
}
