# List all images available to the account (its own and the official ones)
data "durantic_images" "all" {}

# UUIDs of the Ubuntu images by name; empty if there are none.
# To get exactly one image, use the durantic_image data source.
output "ubuntu_images" {
  value = {
    for image in data.durantic_images.all.images : image.name => image.uuid...
    if strcontains(image.name, "ubuntu")
  }
}
