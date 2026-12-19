# Minimal example — every machine at its own pace, in the default steps
resource "durantic_ring" "default" {
  name = "Default"
  slug = "default"
}

# One machine at a time, for a service that must keep a quorum
resource "durantic_ring" "etcd" {
  name = "etcd"
  slug = "etcd"

  failure_count_threshold = 1
  max_in_flight           = 1
  min_settle_seconds      = 120
  stall_timeout_seconds   = 1800

  wave_ladder = [
    { after_seconds = 0, pct = 100 },
  ]
}
