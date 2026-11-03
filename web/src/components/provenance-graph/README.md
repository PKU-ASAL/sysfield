# Showcase provenance graph

Directly ported from `/home/jiandong/workspace/oslab/sysarmor/sysarmor-showcases/sysarmor-showcase/components/sysarmor/provenance-graph.tsx`.

Preserved: custom nodes, technique edges, Dagre layout, React Flow controls, legends and node selection. Adaptations: store inputs became typed props, light-theme contrast, fit-on-data update, inferred edge dashes, responsive legend and scroll behavior. Portal data remains its existing illustrative telemetry, not the showcase's attack samples. Raw records are filtered by the selected node's telemetry batch.
