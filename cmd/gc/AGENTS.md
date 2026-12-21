# Route recovery

Route recovery respects a graph step's `gc.root_store_ref`: a `rig:<name>`
step may recover only a route in that rig (qualify a bare carried pool name),
while a city-scoped step keeps its local route convention. Recovery leaves
containment metadata and holds intact.
