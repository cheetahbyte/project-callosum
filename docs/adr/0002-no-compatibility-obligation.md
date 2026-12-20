# Design features without backward compatibility constraints

During private development, Callosum features need not preserve Axon, Cortex, Crumble or earlier Callosum contracts. Change protocols, configuration, storage formats and their callers together rather than building compatibility layers for intermediate versions. This keeps incremental changes from turning temporary designs into permanent obligations.

Preserving valuable data is a separate decision. If needed, handle it with a deliberate one-time migration outside the feature path. Breaking compatibility does not authorize deleting data.
