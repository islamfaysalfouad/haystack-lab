# Chain: internet -> edge:80 -> app:8080 -> data:8081.
# Each hop trusts the previous security group, not an IP range.
# SSH is open only to my_ip_cidr (needed by rsync/deploy.sh over public IPs).

resource "aws_security_group" "edge" {
  name        = "haystack-edge-sg"
  description = "Edge: HTTP from the internet"
  vpc_id      = aws_vpc.main.id
  tags        = { Name = "haystack-edge-sg" }
}

resource "aws_security_group" "app" {
  name        = "haystack-app-sg"
  description = "App: API port from edge only"
  vpc_id      = aws_vpc.main.id
  tags        = { Name = "haystack-app-sg" }
}

resource "aws_security_group" "data" {
  name        = "haystack-data-sg"
  description = "Data: photostore port from app only"
  vpc_id      = aws_vpc.main.id
  tags        = { Name = "haystack-data-sg" }
}

# --- ingress ---
resource "aws_vpc_security_group_ingress_rule" "edge_http" {
  security_group_id = aws_security_group.edge.id
  cidr_ipv4         = "0.0.0.0/0"
  ip_protocol       = "tcp"
  from_port         = 80
  to_port           = 80
  description       = "HTTP from anywhere"
}

resource "aws_vpc_security_group_ingress_rule" "app_from_edge" {
  security_group_id            = aws_security_group.app.id
  referenced_security_group_id = aws_security_group.edge.id
  ip_protocol                  = "tcp"
  from_port                    = 8080
  to_port                      = 8080
  description                  = "API from edge"
}

resource "aws_vpc_security_group_ingress_rule" "data_from_app" {
  security_group_id            = aws_security_group.data.id
  referenced_security_group_id = aws_security_group.app.id
  ip_protocol                  = "tcp"
  from_port                    = 8081
  to_port                      = 8081
  description                  = "Photostore from app"
}

# Prometheus (on the edge machine) scrapes node_exporter on the other two machines.
resource "aws_vpc_security_group_ingress_rule" "node_exporter" {
  for_each = {
    app  = aws_security_group.app.id
    data = aws_security_group.data.id
  }

  security_group_id            = each.value
  referenced_security_group_id = aws_security_group.edge.id
  ip_protocol                  = "tcp"
  from_port                    = 9100
  to_port                      = 9100
  description                  = "node_exporter from edge (Prometheus)"
}

resource "aws_vpc_security_group_ingress_rule" "ssh" {
  for_each = {
    edge = aws_security_group.edge.id
    app  = aws_security_group.app.id
    data = aws_security_group.data.id
  }

  security_group_id = each.value
  cidr_ipv4         = var.my_ip_cidr
  ip_protocol       = "tcp"
  from_port         = 22
  to_port           = 22
  description       = "SSH from my IP"
}

# --- egress (apt, docker pull, go modules) ---
resource "aws_vpc_security_group_egress_rule" "all_out" {
  for_each = {
    edge = aws_security_group.edge.id
    app  = aws_security_group.app.id
    data = aws_security_group.data.id
  }

  security_group_id = each.value
  cidr_ipv4         = "0.0.0.0/0"
  ip_protocol       = "-1"
  description       = "All outbound"
}
