import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import net.minecraft.SharedConstants;
import net.minecraft.core.registries.BuiltInRegistries;
import net.minecraft.server.Bootstrap;

public class BlastFacts {
    public static void main(String[] args) throws Exception {
        SharedConstants.tryDetectVersion();
        Bootstrap.bootStrap();
        var blocks = BuiltInRegistries.BLOCK;
        var rows = new ArrayList<String>();
        for (var block : blocks) {
            rows.add(blocks.getId(block) + "\t" + blocks.getKey(block) + "\t" + Float.toString(block.getExplosionResistance()));
        }
        Files.write(Path.of(args[0]), rows);
    }
}
