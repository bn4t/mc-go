import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.Collections;
import net.minecraft.SharedConstants;
import net.minecraft.core.registries.BuiltInRegistries;
import net.minecraft.server.Bootstrap;
import net.minecraft.world.entity.EntityType;
import net.minecraft.world.entity.LivingEntity;
import net.minecraft.world.entity.ai.attributes.AttributeSupplier;
import net.minecraft.world.entity.ai.attributes.DefaultAttributes;

// Export the public registry and supplier values, including explicit zeroes.
public final class AttributeSuppliers {
    @SuppressWarnings("unchecked")
    private static AttributeSupplier supplier(EntityType<?> type) {
        // The registry mixes all entity kinds. Only types with a living
        // supplier pass the hasSupplier check in the loop below.
        return DefaultAttributes.getSupplier((EntityType<? extends LivingEntity>) type);
    }

    public static void main(String[] args) throws Exception {
        SharedConstants.tryDetectVersion();
        Bootstrap.bootStrap();
        var rows = new ArrayList<String>();
        var attributes = BuiltInRegistries.ATTRIBUTE;
        var entities = BuiltInRegistries.ENTITY_TYPE;
        for (var attribute : attributes) {
            rows.add("#default\t" + attributes.getKey(attribute).getPath() + "\t" + attribute.getDefaultValue());
        }
        for (var type : entities) {
            if (!DefaultAttributes.hasSupplier(type)) {
                continue;
            }
            var values = supplier(type);
            for (var attribute : attributes) {
                var holder = attributes.wrapAsHolder(attribute);
                if (values.hasAttribute(holder)) {
                    rows.add(entities.getKey(type).getPath() + "\t"
                        + attributes.getKey(attribute).getPath() + "\t" + values.getBaseValue(holder));
                }
            }
        }
        Collections.sort(rows);
        Files.writeString(Path.of(args[0]), String.join("\n", rows) + "\n");
    }
}
