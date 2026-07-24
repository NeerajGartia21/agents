# Custom Grafana image for Render: bakes in the datasource + dashboard so no
# volume mounts are needed. Build context is deploy/grafana (see render.yaml).
FROM grafana/grafana:11.3.0

# Datasource (env-driven) + dashboard provider + dashboard JSON.
COPY render-datasource.yml            /etc/grafana/provisioning/datasources/logsdb.yml
COPY provisioning/dashboards/provider.yml /etc/grafana/provisioning/dashboards/provider.yml
COPY dashboards/                      /var/lib/grafana/dashboards/
COPY render-entrypoint.sh             /render-entrypoint.sh

USER root
RUN chmod +x /render-entrypoint.sh
USER grafana

ENTRYPOINT ["/render-entrypoint.sh"]
