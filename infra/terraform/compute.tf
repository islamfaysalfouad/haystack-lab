# Newest Ubuntu 24.04 LTS image published by Canonical.
data "aws_ami" "ubuntu" {
  most_recent = true
  owners      = ["099720109477"] # Canonical

  filter {
    name   = "name"
    values = ["ubuntu/images/hvm-ssd-gp3/ubuntu-noble-24.04-amd64-server-*"]
  }

  filter {
    name   = "virtualization-type"
    values = ["hvm"]
  }
}

# The key pair already exists (we created it once by hand). We only read it.
data "aws_key_pair" "haystack" {
  key_name = var.key_name
}

locals {
  machines = {
    edge = aws_security_group.edge.id
    app  = aws_security_group.app.id
    data = aws_security_group.data.id
  }
}

resource "aws_instance" "node" {
  for_each = local.machines

  ami                    = data.aws_ami.ubuntu.id
  instance_type          = var.instance_type
  subnet_id              = aws_subnet.public.id
  private_ip             = var.private_ips[each.key]
  vpc_security_group_ids = [each.value]
  key_name               = data.aws_key_pair.haystack.key_name
  user_data              = file("${path.module}/user-data.sh")

  # Re-run cloud-init if the script changes, instead of keeping stale machines.
  user_data_replace_on_change = true

  root_block_device {
    volume_size           = 20
    volume_type           = "gp3"
    delete_on_termination = true
  }

  metadata_options {
    http_tokens = "required" # IMDSv2 only
  }

  # deploy.sh finds machines by this tag.
  tags = { Name = "haystack-${each.key}" }

  depends_on = [aws_internet_gateway.igw]
}
