package blackbox

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"mc-go/internal/server"
)

func requireNativePacketTargets(t *testing.T, files map[string]string, configure func(*server.Server)) (targets, int) {
	t.Helper()
	if os.Getenv(targetProp) != "" {
		t.Skipf("%s mode: this test requires control of both servers", targetProp)
	}
	jar := blackboxJar(t)
	var ports [3]int
	var reservations [3]net.Listener
	defer func() {
		for _, reserve := range reservations {
			if reserve != nil {
				_ = reserve.Close()
			}
		}
	}()
	for i := range ports {
		reserve, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Skipf("loopback binds blocked: %v", err)
		}
		reservations[i] = reserve
		ports[i] = reserve.Addr().(*net.TCPAddr).Port
	}
	for i, reserve := range reservations {
		_ = reserve.Close()
		reservations[i] = nil
	}
	base := os.Getenv("JAVA_TOOL_OPTIONS")
	t.Setenv("JAVA_TOOL_OPTIONS", fmt.Sprintf("%s -DMC_DEBUG_ENABLED=true -DMC_DEBUG_DEV_COMMANDS=true -agentlib:jdwp=transport=dt_socket,server=y,suspend=n,address=127.0.0.1:%d", base, ports[1]))
	vanilla, stop := startVanillaCfgFiles(t, jar, ports[0], nil, files)
	t.Setenv("JAVA_TOOL_OPTIONS", base)
	mcgo := startMcGoCfg(t, ports[2], configure)
	return targets{vanilla: vanilla, mcgo: mcgo, cleanup: stop}, ports[1]
}

// invokeNativePacket triggers a native packet from the official server
// thread through a loopback-only debug connection.
func invokeNativePacket(t *testing.T, debugPort int, operation ...string) {
	t.Helper()
	driver := filepath.Join(t.TempDir(), "InvokePacket.java")
	if err := os.WriteFile(driver, []byte(nativePacketDriver), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	args := append([]string{"--add-modules", "jdk.jdi", driver, strconv.Itoa(debugPort)}, operation...)
	out, err := exec.CommandContext(ctx, "java", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("invoke native packet: %v\n%s", err, out)
	}
}

const nativePacketDriver = `
import com.sun.jdi.*;
import com.sun.jdi.connect.*;
import com.sun.jdi.event.*;
import com.sun.jdi.request.*;
import java.util.List;

class InvokePacket {
    public static void main(String[] args) throws Exception {
        AttachingConnector socket = Bootstrap.virtualMachineManager().attachingConnectors().stream()
            .filter(c -> c.name().equals("com.sun.jdi.SocketAttach")).findFirst().orElseThrow();
        var settings = socket.defaultArguments();
        settings.get("hostname").setValue("127.0.0.1");
        settings.get("port").setValue(args[0]);
        settings.get("timeout").setValue("3000");
        VirtualMachine vm = socket.attach(settings);
        try {
            var request = vm.eventRequestManager().createMethodEntryRequest();
            request.addClassFilter("net.minecraft.server.MinecraftServer");
            request.setSuspendPolicy(EventRequest.SUSPEND_EVENT_THREAD);
            request.enable();
            for (;;) {
                EventSet events = vm.eventQueue().remove(10000);
                if (events == null) throw new IllegalStateException("no Minecraft server tick");
                try {
                    for (Event event : events) {
                        if (event instanceof MethodEntryEvent m && m.method().name().equals("tickServer")) {
                            ObjectReference server = m.thread().frame(0).thisObject();
                            request.disable();
                            switch (args[1]) {
                                case "disk-warning" -> sendDiskWarning(server, m.thread());
                                case "clear-dialog" -> clearDialog(vm, server, m.thread(), args[2]);
                                case "store-cookie" -> storeCookie(vm, server, m.thread(), args[2], args[3]);
                                case "report-details" -> reportDetails(vm, server, m.thread());
                                case "transfer" -> transfer(vm, server, m.thread(), args[2], Integer.parseInt(args[3]));
                                case "play-chat-ui" -> sendChatUI(vm, server, m.thread());
                                case "play-links" -> sendPlayLinks(vm, server, m.thread());
                                case "login-query" -> sendLoginQuery(vm, server, m.thread(), Integer.parseInt(args[2]), args[3]);
                                case "chat-and-payload" -> sendChatAndPayload(vm, server, m.thread());
                                case "pack-lifecycle" -> sendPackLifecycle(vm, server, m.thread());
                                case "player-presentation" -> sendPlayerPresentation(vm, server, m.thread(), args[2]);
                                case "bossbar-flags" -> bossbarFlags(vm, server, m.thread(), args[2], args[3]);
                                case "map-patches" -> sendMapPatches(vm, server, m.thread());
                                case "ping" -> sendPing(vm, server, m.thread(), Integer.parseInt(args[2]));
                                case "cookie-request" -> requestCookie(vm, server, m.thread(), args[2]);
                                default -> throw new IllegalArgumentException(args[1]);
                            }
                            return;
                        }
                    }
                } finally {
                    events.resume();
                }
            }
        } finally {
            vm.dispose();
        }
    }

    private static void sendDiskWarning(ObjectReference server, ThreadReference thread) throws Exception {
        Method warn = ((ClassType) server.referenceType()).concreteMethodByName("sendLowDiskSpaceWarning", "()V");
        server.invokeMethod(thread, warn, List.of(), ObjectReference.INVOKE_SINGLE_THREADED);
    }

    private static void clearDialog(VirtualMachine vm, ObjectReference server, ThreadReference thread, String uuid) throws Exception {
        int flags = ObjectReference.INVOKE_SINGLE_THREADED;
        ClassType uuidType = (ClassType) vm.classesByName("java.util.UUID").getFirst();
        Method parse = uuidType.concreteMethodByName("fromString", "(Ljava/lang/String;)Ljava/util/UUID;");
        Value id = uuidType.invokeMethod(thread, parse, List.of(vm.mirrorOf(uuid)), flags);
        ClassType commands = (ClassType) vm.classesByName("net.minecraft.server.commands.DebugConfigCommand").getFirst();
        Method find = commands.concreteMethodByName("findConfigPlayer", "(Lnet/minecraft/server/MinecraftServer;Ljava/util/UUID;)Lnet/minecraft/server/network/ServerConfigurationPacketListenerImpl;");
        ObjectReference target = (ObjectReference) commands.invokeMethod(thread, find, List.of(server, id), flags);
        if (target == null) throw new IllegalStateException("target isn't configuring");
        ClassType clear = (ClassType) vm.classesByName("net.minecraft.network.protocol.common.ClientboundClearDialogPacket").getFirst();
        Value packet = clear.getValue(clear.fieldByName("INSTANCE"));
        Method send = ((ClassType) target.referenceType()).concreteMethodByName("send", "(Lnet/minecraft/network/protocol/Packet;)V");
        target.invokeMethod(thread, send, List.of(packet), flags);
    }

    private static void storeCookie(VirtualMachine vm, ObjectReference server, ThreadReference thread, String key, String hex) throws Exception {
        int flags = ObjectReference.INVOKE_SINGLE_THREADED;
        ClassType identifiers = (ClassType) vm.classesByName("net.minecraft.resources.Identifier").getFirst();
        Method parse = identifiers.concreteMethodByName("parse", "(Ljava/lang/String;)Lnet/minecraft/resources/Identifier;");
        Value id = identifiers.invokeMethod(thread, parse, List.of(vm.mirrorOf(key)), flags);
        byte[] payload = java.util.HexFormat.of().parseHex(hex);
        ArrayType bytesType = (ArrayType) vm.classesByName("byte[]").getFirst();
        ArrayReference bytes = bytesType.newInstance(payload.length);
        List<Value> values = new java.util.ArrayList<>(payload.length);
        for (byte value : payload) values.add(vm.mirrorOf(value));
        bytes.setValues(values);
        ClassType packetType = (ClassType) vm.classesByName("net.minecraft.network.protocol.common.ClientboundStoreCookiePacket").getFirst();
        Method constructor = packetType.concreteMethodByName("<init>", "(Lnet/minecraft/resources/Identifier;[B)V");
        ObjectReference packet = packetType.newInstance(thread, constructor, List.of(id, bytes), flags);
        broadcastCommonPacket(vm, server, thread, packet);
    }

    private static void sendPing(VirtualMachine vm, ObjectReference server, ThreadReference thread, int token) throws Exception {
        int flags = ObjectReference.INVOKE_SINGLE_THREADED;
        ClassType packetType = (ClassType) vm.classesByName("net.minecraft.network.protocol.common.ClientboundPingPacket").getFirst();
        Method constructor = packetType.concreteMethodByName("<init>", "(I)V");
        ObjectReference packet = packetType.newInstance(thread, constructor, List.of(vm.mirrorOf(token)), flags);
        broadcastCommonPacket(vm, server, thread, packet);
    }

    private static void requestCookie(VirtualMachine vm, ObjectReference server, ThreadReference thread, String key) throws Exception {
        int flags = ObjectReference.INVOKE_SINGLE_THREADED;
        ClassType identifiers = (ClassType) vm.classesByName("net.minecraft.resources.Identifier").getFirst();
        Method parse = identifiers.concreteMethodByName("parse", "(Ljava/lang/String;)Lnet/minecraft/resources/Identifier;");
        Value id = identifiers.invokeMethod(thread, parse, List.of(vm.mirrorOf(key)), flags);
        ClassType packetType = (ClassType) vm.classesByName("net.minecraft.network.protocol.cookie.ClientboundCookieRequestPacket").getFirst();
        Method constructor = packetType.concreteMethodByName("<init>", "(Lnet/minecraft/resources/Identifier;)V");
        ObjectReference packet = packetType.newInstance(thread, constructor, List.of(id), flags);
        broadcastCommonPacket(vm, server, thread, packet);
    }

    private static void reportDetails(VirtualMachine vm, ObjectReference server, ThreadReference thread) throws Exception {
        int flags = ObjectReference.INVOKE_SINGLE_THREADED;
        ClassType mapType = (ClassType) vm.classesByName("java.util.LinkedHashMap").getFirst();
        Method mapConstructor = mapType.concreteMethodByName("<init>", "()V");
        ObjectReference map = mapType.newInstance(thread, mapConstructor, List.of(), flags);
        Method put = mapType.concreteMethodByName("put", "(Ljava/lang/Object;Ljava/lang/Object;)Ljava/lang/Object;");
        map.invokeMethod(thread, put, List.of(vm.mirrorOf("Region"), vm.mirrorOf("north")), flags);
        map.invokeMethod(thread, put, List.of(vm.mirrorOf("Shard"), vm.mirrorOf("é🌎")), flags);
        ClassType packetType = (ClassType) vm.classesByName("net.minecraft.network.protocol.common.ClientboundCustomReportDetailsPacket").getFirst();
        Method constructor = packetType.concreteMethodByName("<init>", "(Ljava/util/Map;)V");
        ObjectReference packet = packetType.newInstance(thread, constructor, List.of(map), flags);
        broadcastCommonPacket(vm, server, thread, packet);
    }

    private static void transfer(VirtualMachine vm, ObjectReference server, ThreadReference thread, String host, int port) throws Exception {
        ClassType type = (ClassType) vm.classesByName("net.minecraft.network.protocol.common.ClientboundTransferPacket").getFirst();
        Method constructor = type.concreteMethodByName("<init>", "(Ljava/lang/String;I)V");
        ObjectReference packet = type.newInstance(thread, constructor, List.of(vm.mirrorOf(host), vm.mirrorOf(port)), ObjectReference.INVOKE_SINGLE_THREADED);
        broadcastCommonPacket(vm, server, thread, packet);
    }

    private static void sendChatUI(VirtualMachine vm, ObjectReference server, ThreadReference thread) throws Exception {
        int flags = ObjectReference.INVOKE_SINGLE_THREADED;
        InterfaceType components = (InterfaceType) vm.classesByName("net.minecraft.network.chat.Component").getFirst();
        Method literal = components.methodsByName("literal", "(Ljava/lang/String;)Lnet/minecraft/network/chat/MutableComponent;").getFirst();
        Value header = components.invokeMethod(thread, literal, List.of(vm.mirrorOf("Server")), flags);
        Value footer = components.invokeMethod(thread, literal, List.of(vm.mirrorOf("Status 🌎")), flags);
        ClassType tabs = (ClassType) vm.classesByName("net.minecraft.network.protocol.game.ClientboundTabListPacket").getFirst();
        Method tabConstructor = tabs.concreteMethodByName("<init>", "(Lnet/minecraft/network/chat/Component;Lnet/minecraft/network/chat/Component;)V");
        ObjectReference tabPacket = tabs.newInstance(thread, tabConstructor, List.of(header, footer), flags);
        broadcastCommonPacket(vm, server, thread, tabPacket);

        ClassType classType = (ClassType) vm.classesByName("java.lang.Class").getFirst();
        Method loadClass = classType.concreteMethodByName("forName", "(Ljava/lang/String;ZLjava/lang/ClassLoader;)Ljava/lang/Class;");
        Value actionName = vm.mirrorOf("net.minecraft.network.protocol.game.ClientboundCustomChatCompletionsPacket$Action");
        ClassObjectReference actionClass = (ClassObjectReference) classType.invokeMethod(thread, loadClass, List.of(actionName, vm.mirrorOf(true), server.referenceType().classLoader()), flags);
        ClassType types = (ClassType) actionClass.reflectedType();
        InterfaceType listType = (InterfaceType) vm.classesByName("java.util.List").getFirst();
        Method of = listType.methodsByName("of", "(Ljava/lang/Object;Ljava/lang/Object;)Ljava/util/List;").getFirst();
        Value entries = listType.invokeMethod(thread, of, List.of(vm.mirrorOf("alpha"), vm.mirrorOf("β")), flags);
        ClassType completions = (ClassType) vm.classesByName("net.minecraft.network.protocol.game.ClientboundCustomChatCompletionsPacket").getFirst();
        Method completionConstructor = completions.concreteMethodByName("<init>", "(Lnet/minecraft/network/protocol/game/ClientboundCustomChatCompletionsPacket$Action;Ljava/util/List;)V");
        for (String action : List.of("ADD", "REMOVE", "SET")) {
            Value mode = types.getValue(types.fieldByName(action));
            ObjectReference packet = completions.newInstance(thread, completionConstructor, List.of(mode, entries), flags);
            broadcastCommonPacket(vm, server, thread, packet);
        }
    }

    private static void sendPlayLinks(VirtualMachine vm, ObjectReference server, ThreadReference thread) throws Exception {
        int flags = ObjectReference.INVOKE_SINGLE_THREADED;
        ClassType classType = (ClassType) vm.classesByName("java.lang.Class").getFirst();
        Method loadClass = classType.concreteMethodByName("forName", "(Ljava/lang/String;ZLjava/lang/ClassLoader;)Ljava/lang/Class;");
        Value typeName = vm.mirrorOf("net.minecraft.server.ServerLinks$KnownLinkType");
        ClassObjectReference knownClass = (ClassObjectReference) classType.invokeMethod(thread, loadClass, List.of(typeName, vm.mirrorOf(true), server.referenceType().classLoader()), flags);
        ClassType known = (ClassType) knownClass.reflectedType();
        Value support = known.getValue(known.fieldByName("SUPPORT"));
        InterfaceType components = (InterfaceType) vm.classesByName("net.minecraft.network.chat.Component").getFirst();
        Method literal = components.methodsByName("literal", "(Ljava/lang/String;)Lnet/minecraft/network/chat/MutableComponent;").getFirst();
        Value label = components.invokeMethod(thread, literal, List.of(vm.mirrorOf("Docs🌎")), flags);
        ClassType either = (ClassType) vm.classesByName("com.mojang.datafixers.util.Either").getFirst();
        Method left = either.concreteMethodByName("left", "(Ljava/lang/Object;)Lcom/mojang/datafixers/util/Either;");
        Method right = either.concreteMethodByName("right", "(Ljava/lang/Object;)Lcom/mojang/datafixers/util/Either;");
        Value supportType = either.invokeMethod(thread, left, List.of(support), flags);
        Value customType = either.invokeMethod(thread, right, List.of(label), flags);
        ClassType entry = (ClassType) vm.classesByName("net.minecraft.server.ServerLinks$UntrustedEntry").getFirst();
        Method createEntry = entry.concreteMethodByName("<init>", "(Lcom/mojang/datafixers/util/Either;Ljava/lang/String;)V");
        Value first = entry.newInstance(thread, createEntry, List.of(supportType, vm.mirrorOf("https://example.invalid/help")), flags);
        Value second = entry.newInstance(thread, createEntry, List.of(customType, vm.mirrorOf("https://example.invalid/docs")), flags);
        InterfaceType listType = (InterfaceType) vm.classesByName("java.util.List").getFirst();
        Method of = listType.methodsByName("of", "(Ljava/lang/Object;Ljava/lang/Object;)Ljava/util/List;").getFirst();
        Value entries = listType.invokeMethod(thread, of, List.of(first, second), flags);
        ClassType links = (ClassType) vm.classesByName("net.minecraft.network.protocol.common.ClientboundServerLinksPacket").getFirst();
        Method constructor = links.concreteMethodByName("<init>", "(Ljava/util/List;)V");
        ObjectReference packet = links.newInstance(thread, constructor, List.of(entries), flags);
        broadcastCommonPacket(vm, server, thread, packet);
    }

    private static void sendLoginQuery(VirtualMachine vm, ObjectReference server, ThreadReference thread, int transaction, String channel) throws Exception {
        int flags = ObjectReference.INVOKE_SINGLE_THREADED;
        ClassType identifiers = (ClassType) vm.classesByName("net.minecraft.resources.Identifier").getFirst();
        Method parse = identifiers.concreteMethodByName("parse", "(Ljava/lang/String;)Lnet/minecraft/resources/Identifier;");
        Value id = identifiers.invokeMethod(thread, parse, List.of(vm.mirrorOf(channel)), flags);
        ClassType classType = (ClassType) vm.classesByName("java.lang.Class").getFirst();
        Method loadClass = classType.concreteMethodByName("forName", "(Ljava/lang/String;ZLjava/lang/ClassLoader;)Ljava/lang/Class;");
        Value payloadName = vm.mirrorOf("net.minecraft.network.protocol.login.custom.DiscardedQueryPayload");
        ClassObjectReference payloadClass = (ClassObjectReference) classType.invokeMethod(thread, loadClass, List.of(payloadName, vm.mirrorOf(true), server.referenceType().classLoader()), flags);
        ClassType payload = (ClassType) payloadClass.reflectedType();
        Method payloadConstructor = payload.concreteMethodByName("<init>", "(Lnet/minecraft/resources/Identifier;)V");
        Value empty = payload.newInstance(thread, payloadConstructor, List.of(id), flags);
        ClassType query = (ClassType) vm.classesByName("net.minecraft.network.protocol.login.ClientboundCustomQueryPacket").getFirst();
        Method queryConstructor = query.concreteMethodByName("<init>", "(ILnet/minecraft/network/protocol/login/custom/CustomQueryPayload;)V");
        ObjectReference packet = query.newInstance(thread, queryConstructor, List.of(vm.mirrorOf(transaction), empty), flags);
        broadcastCommonPacket(vm, server, thread, packet);
    }

    private static ClassType loadWireClass(VirtualMachine vm, ObjectReference server, ThreadReference thread, String name) throws Exception {
        ClassType classType = (ClassType) vm.classesByName("java.lang.Class").getFirst();
        Method load = classType.concreteMethodByName("forName", "(Ljava/lang/String;ZLjava/lang/ClassLoader;)Ljava/lang/Class;");
        ClassObjectReference type = (ClassObjectReference) classType.invokeMethod(thread, load, List.of(vm.mirrorOf(name), vm.mirrorOf(true), server.referenceType().classLoader()), ObjectReference.INVOKE_SINGLE_THREADED);
        return (ClassType) type.reflectedType();
    }

    private static void sendChatAndPayload(VirtualMachine vm, ObjectReference server, ThreadReference thread) throws Exception {
        int flags = ObjectReference.INVOKE_SINGLE_THREADED;
        String play = "net.minecraft.server.network.ServerGamePacketListenerImpl";
        String config = "net.minecraft.server.network.ServerConfigurationPacketListenerImpl";
        ClassType reset = loadWireClass(vm, server, thread, "net.minecraft.network.protocol.configuration.ClientboundResetChatPacket");
        broadcastPacketToListener(vm, server, thread, (ObjectReference) reset.getValue(reset.fieldByName("INSTANCE")), config);

        ClassType brandType = loadWireClass(vm, server, thread, "net.minecraft.network.protocol.common.custom.BrandPayload");
        Value brand = brandType.newInstance(thread, brandType.concreteMethodByName("<init>", "(Ljava/lang/String;)V"), List.of(vm.mirrorOf("interop")), flags);
        ClassType payloadType = loadWireClass(vm, server, thread, "net.minecraft.network.protocol.common.ClientboundCustomPayloadPacket");
        Method createPayload = payloadType.concreteMethodByName("<init>", "(Lnet/minecraft/network/protocol/common/custom/CustomPacketPayload;)V");
        ObjectReference payload = payloadType.newInstance(thread, createPayload, List.of(brand), flags);
        broadcastPacketToListener(vm, server, thread, payload, play);

        ClassType identifiers = loadWireClass(vm, server, thread, "net.minecraft.resources.Identifier");
        Method parse = identifiers.concreteMethodByName("parse", "(Ljava/lang/String;)Lnet/minecraft/resources/Identifier;");
        Value channel = identifiers.invokeMethod(thread, parse, List.of(vm.mirrorOf("example:opaque")), flags);
        ClassType discarded = loadWireClass(vm, server, thread, "net.minecraft.network.protocol.common.custom.DiscardedPayload");
        Value unknown = discarded.newInstance(thread, discarded.concreteMethodByName("<init>", "(Lnet/minecraft/resources/Identifier;)V"), List.of(channel), flags);
        ObjectReference opaque = payloadType.newInstance(thread, createPayload, List.of(unknown), flags);
        broadcastPacketToListener(vm, server, thread, opaque, play);

        ClassType signatureType = loadWireClass(vm, server, thread, "net.minecraft.network.chat.MessageSignature");
        ArrayType bytesType = (ArrayType) vm.classesByName("byte[]").getFirst();
        ArrayReference signatureBytes = bytesType.newInstance(256);
        List<Value> input = new java.util.ArrayList<>(256);
        for (int i = 0; i < 256; i++) input.add(vm.mirrorOf((byte)i));
        signatureBytes.setValues(input);
        Value signature = signatureType.newInstance(thread, signatureType.concreteMethodByName("<init>", "([B)V"), List.of(signatureBytes), flags);
        ClassType packedType = loadWireClass(vm, server, thread, "net.minecraft.network.chat.MessageSignature$Packed");
        Value full = packedType.newInstance(thread, packedType.concreteMethodByName("<init>", "(Lnet/minecraft/network/chat/MessageSignature;)V"), List.of(signature), flags);
        Value cached = packedType.newInstance(thread, packedType.concreteMethodByName("<init>", "(I)V"), List.of(vm.mirrorOf(3)), flags);
        ClassType delete = loadWireClass(vm, server, thread, "net.minecraft.network.protocol.game.ClientboundDeleteChatPacket");
        Method createDelete = delete.concreteMethodByName("<init>", "(Lnet/minecraft/network/chat/MessageSignature$Packed;)V");
        for (Value packed : List.of(full, cached)) {
            ObjectReference packet = delete.newInstance(thread, createDelete, List.of(packed), flags);
            broadcastPacketToListener(vm, server, thread, packet, play);
        }
    }

    private static void sendPackLifecycle(VirtualMachine vm, ObjectReference server, ThreadReference thread) throws Exception {
        int flags = ObjectReference.INVOKE_SINGLE_THREADED;
        ClassType optional = (ClassType) vm.classesByName("java.util.Optional").getFirst();
        Method emptyMethod = optional.concreteMethodByName("empty", "()Ljava/util/Optional;");
        Value empty = optional.invokeMethod(thread, emptyMethod, List.of(), flags);
        ClassType uuid = (ClassType) vm.classesByName("java.util.UUID").getFirst();
        Method parse = uuid.concreteMethodByName("fromString", "(Ljava/lang/String;)Ljava/util/UUID;");
        Value id = uuid.invokeMethod(thread, parse, List.of(vm.mirrorOf("01234567-89ab-cdef-8123-456789abcdef")), flags);
        ClassType push = (ClassType) vm.classesByName("net.minecraft.network.protocol.common.ClientboundResourcePackPushPacket").getFirst();
        Method makePush = push.concreteMethodByName("<init>", "(Ljava/util/UUID;Ljava/lang/String;Ljava/lang/String;ZLjava/util/Optional;)V");
        ObjectReference offer = push.newInstance(thread, makePush, List.of(id, vm.mirrorOf("https://example.invalid/pack.zip"), vm.mirrorOf(""), vm.mirrorOf(false), empty), flags);
        broadcastCommonPacket(vm, server, thread, offer);
        ClassType pop = (ClassType) vm.classesByName("net.minecraft.network.protocol.common.ClientboundResourcePackPopPacket").getFirst();
        Method makePop = pop.concreteMethodByName("<init>", "(Ljava/util/Optional;)V");
        ObjectReference removeAll = pop.newInstance(thread, makePop, List.of(empty), flags);
        broadcastCommonPacket(vm, server, thread, removeAll);
    }

    private static void sendPlayerPresentation(VirtualMachine vm, ObjectReference server, ThreadReference thread, String uuid) throws Exception {
        int flags = ObjectReference.INVOKE_SINGLE_THREADED;
        ClassType uuids = loadWireClass(vm, server, thread, "java.util.UUID");
        Method fromString = uuids.concreteMethodByName("fromString", "(Ljava/lang/String;)Ljava/util/UUID;");
        Value playerID = uuids.invokeMethod(thread, fromString, List.of(vm.mirrorOf(uuid)), flags);
        InterfaceType components = (InterfaceType) vm.classesByName("net.minecraft.network.chat.Component").getFirst();
        Method literal = components.methodsByName("literal", "(Ljava/lang/String;)Lnet/minecraft/network/chat/MutableComponent;").getFirst();
        Value label = components.invokeMethod(thread, literal, List.of(vm.mirrorOf("Visitor 🌎")), flags);

        ClassType row = loadWireClass(vm, server, thread, "net.minecraft.network.protocol.game.ClientboundPlayerInfoUpdatePacket$Entry");
        Method makeRow = row.concreteMethodByName("<init>", "(Ljava/util/UUID;Lcom/mojang/authlib/GameProfile;ZILnet/minecraft/world/level/GameType;Lnet/minecraft/network/chat/Component;ZILnet/minecraft/network/chat/RemoteChatSession$Data;)V");
        ClassType update = loadWireClass(vm, server, thread, "net.minecraft.network.protocol.game.ClientboundPlayerInfoUpdatePacket");
        Method makeUpdate = update.concreteMethodByName("<init>", "(Lnet/minecraft/network/RegistryFriendlyByteBuf;)V");
        ClassType registryBuffer = loadWireClass(vm, server, thread, "net.minecraft.network.RegistryFriendlyByteBuf");
        Method wrap = registryBuffer.concreteMethodByName("<init>", "(Lio/netty/buffer/ByteBuf;Lnet/minecraft/core/RegistryAccess;)V");
        Method writeByte = registryBuffer.concreteMethodByName("writeByte", "(I)Lnet/minecraft/network/FriendlyByteBuf;");
        Method writeCount = registryBuffer.concreteMethodByName("writeVarInt", "(I)Lnet/minecraft/network/FriendlyByteBuf;");
        ClassType unpooled = loadWireClass(vm, server, thread, "io.netty.buffer.Unpooled");
        Method buffer = unpooled.concreteMethodByName("buffer", "()Lio/netty/buffer/ByteBuf;");
        Method registries = ((ClassType) server.referenceType()).concreteMethodByName("registryAccess", "()Lnet/minecraft/core/RegistryAccess$Frozen;");
        Value access = server.invokeMethod(thread, registries, List.of(), flags);
        for (boolean reset : List.of(false, true)) {
            ObjectReference entry = row.newInstance(thread, makeRow, java.util.Arrays.asList(playerID, null, vm.mirrorOf(reset), vm.mirrorOf(0), null, reset ? null : label, vm.mirrorOf(false), vm.mirrorOf(reset ? 0 : 42), null), flags);
            Value storage = unpooled.invokeMethod(thread, buffer, List.of(), flags);
            ObjectReference input = registryBuffer.newInstance(thread, wrap, List.of(storage, access), flags);
            input.invokeMethod(thread, writeByte, List.of(vm.mirrorOf(0x68)), flags);
            input.invokeMethod(thread, writeCount, List.of(vm.mirrorOf(0)), flags);
            ObjectReference packet = update.newInstance(thread, makeUpdate, List.of(input), flags);
            ObjectReference entries = (ObjectReference) packet.getValue(update.fieldByName("entries"));
            Method add = ((ClassType) entries.referenceType()).concreteMethodByName("add", "(Ljava/lang/Object;)Z");
            entries.invokeMethod(thread, add, List.of(entry), flags);
            broadcastCommonPacket(vm, server, thread, packet);
        }
    }


    private static void bossbarFlags(VirtualMachine vm, ObjectReference server, ThreadReference thread, String name, String masks) throws Exception {
        int flags = ObjectReference.INVOKE_SINGLE_THREADED;
        ClassType ids = (ClassType) vm.classesByName("net.minecraft.resources.Identifier").getFirst();
        Method parse = ids.concreteMethodByName("parse", "(Ljava/lang/String;)Lnet/minecraft/resources/Identifier;");
        Value id = ids.invokeMethod(thread, parse, List.of(vm.mirrorOf(name)), flags);
        Method bars = ((ClassType) server.referenceType()).concreteMethodByName("getCustomBossEvents", "()Lnet/minecraft/server/bossevents/CustomBossEvents;");
        ObjectReference registry = (ObjectReference) server.invokeMethod(thread, bars, List.of(), flags);
        Method get = ((ClassType) registry.referenceType()).concreteMethodByName("get", "(Lnet/minecraft/resources/Identifier;)Lnet/minecraft/server/bossevents/CustomBossEvent;");
        ObjectReference bar = (ObjectReference) registry.invokeMethod(thread, get, List.of(id), flags);
        if (bar == null) throw new IllegalStateException("missing bossbar " + name);
        String[] setters = {"setDarkenScreen", "setPlayBossMusic", "setCreateWorldFog"};
        for (char c : masks.toCharArray()) {
            int mask = Character.digit(c, 8);
            if (mask < 0) throw new IllegalArgumentException("bad mask " + c);
            for (int bit = 0; bit < setters.length; bit++) {
                Method set = ((ClassType) bar.referenceType()).concreteMethodByName(setters[bit], "(Z)Lnet/minecraft/world/BossEvent;");
                bar.invokeMethod(thread, set, List.of(vm.mirrorOf((mask & (1 << bit)) != 0)), flags);
            }
        }
    }

    private static void sendMapPatches(VirtualMachine vm, ObjectReference server, ThreadReference thread) throws Exception {
        int flags = ObjectReference.INVOKE_SINGLE_THREADED;
        String maps = "net.minecraft.world.level.saveddata.maps.";
        String play = "net.minecraft.server.network.ServerGamePacketListenerImpl";
        ClassType mapType = loadWireClass(vm, server, thread, maps + "MapId");
        Value map = mapType.newInstance(thread, mapType.concreteMethodByName("<init>", "(I)V"), List.of(vm.mirrorOf(300)), flags);
        ClassType patchType = loadWireClass(vm, server, thread, maps + "MapItemSavedData$MapPatch");
        ArrayType byteType = (ArrayType) vm.classesByName("byte[]").getFirst();
        ArrayReference pixels = byteType.newInstance(4);
        pixels.setValues(List.of(vm.mirrorOf((byte) 0), vm.mirrorOf((byte) 0x29), vm.mirrorOf((byte) 0x80), vm.mirrorOf((byte) 0xff)));
        Method patchConstructor = patchType.concreteMethodByName("<init>", "(IIII[B)V");
        Value patch = patchType.newInstance(thread, patchConstructor,
            List.of(vm.mirrorOf(126), vm.mirrorOf(2), vm.mirrorOf(2), vm.mirrorOf(2), pixels), flags);
        ClassType packetType = loadWireClass(vm, server, thread, "net.minecraft.network.protocol.game.ClientboundMapItemDataPacket");
        Method packetConstructor = packetType.concreteMethodByName("<init>",
            "(Lnet/minecraft/world/level/saveddata/maps/MapId;BZLjava/util/Collection;Lnet/minecraft/world/level/saveddata/maps/MapItemSavedData$MapPatch;)V");
        ObjectReference packet = packetType.newInstance(thread, packetConstructor,
            java.util.Arrays.asList(map, vm.mirrorOf((byte) 3), vm.mirrorOf(true), null, patch), flags);
        broadcastPacketToListener(vm, server, thread, packet, play);

        ClassType listType = loadWireClass(vm, server, thread, "java.util.ArrayList");
        ObjectReference decorations = listType.newInstance(thread, listType.concreteMethodByName("<init>", "()V"), List.of(), flags);
        packet = packetType.newInstance(thread, packetConstructor,
            java.util.Arrays.asList(map, vm.mirrorOf((byte) 3), vm.mirrorOf(true), decorations, null), flags);
        broadcastPacketToListener(vm, server, thread, packet, play);

        ClassType types = loadWireClass(vm, server, thread, maps + "MapDecorationTypes");
        ClassType decorationType = loadWireClass(vm, server, thread, maps + "MapDecoration");
        ClassType optional = loadWireClass(vm, server, thread, "java.util.Optional");
        InterfaceType components = (InterfaceType) vm.classesByName("net.minecraft.network.chat.Component").getFirst();
        Method literal = components.methodsByName("literal", "(Ljava/lang/String;)Lnet/minecraft/network/chat/MutableComponent;").getFirst();
        Value text = components.invokeMethod(thread, literal, List.of(vm.mirrorOf("Harbor 🌎")), flags);
        Value label = optional.invokeMethod(thread, optional.concreteMethodByName("of", "(Ljava/lang/Object;)Ljava/util/Optional;"), List.of(text), flags);
        Value empty = optional.invokeMethod(thread, optional.concreteMethodByName("empty", "()Ljava/util/Optional;"), List.of(), flags);
        Method decorationConstructor = decorationType.concreteMethodByName("<init>", "(Lnet/minecraft/core/Holder;BBBLjava/util/Optional;)V");
        Method add = listType.concreteMethodByName("add", "(Ljava/lang/Object;)Z");
        Value red = decorationType.newInstance(thread, decorationConstructor,
            List.of(types.getValue(types.fieldByName("RED_MARKER")), vm.mirrorOf((byte) -128), vm.mirrorOf((byte) 127), vm.mirrorOf((byte) 7), label), flags);
        Value offMap = decorationType.newInstance(thread, decorationConstructor,
            List.of(types.getValue(types.fieldByName("PLAYER_OFF_MAP")), vm.mirrorOf((byte) -1), vm.mirrorOf((byte) 0), vm.mirrorOf((byte) 0), empty), flags);
        decorations.invokeMethod(thread, add, List.of(red), flags);
        decorations.invokeMethod(thread, add, List.of(offMap), flags);
        packet = packetType.newInstance(thread, packetConstructor,
            List.of(map, vm.mirrorOf((byte) 3), vm.mirrorOf(true), decorations, patch), flags);
        broadcastPacketToListener(vm, server, thread, packet, play);
    }

    private static void broadcastCommonPacket(VirtualMachine vm, ObjectReference server, ThreadReference thread, ObjectReference packet) throws Exception {
        broadcastPacketToListener(vm, server, thread, packet, "");
    }

    private static void broadcastPacketToListener(VirtualMachine vm, ObjectReference server, ThreadReference thread, ObjectReference packet, String packetListener) throws Exception {
        int flags = ObjectReference.INVOKE_SINGLE_THREADED;
        Method connections = ((ClassType) server.referenceType()).concreteMethodByName("getConnection", "()Lnet/minecraft/server/network/ServerConnectionListener;");
        ObjectReference listener = (ObjectReference) server.invokeMethod(thread, connections, List.of(), flags);
        Method clients = ((ClassType) listener.referenceType()).concreteMethodByName("getConnections", "()Ljava/util/List;");
        ObjectReference list = (ObjectReference) listener.invokeMethod(thread, clients, List.of(), flags);
        ClassType listType = (ClassType) list.referenceType();
        Method size = listType.concreteMethodByName("size", "()I");
        Method get = listType.concreteMethodByName("get", "(I)Ljava/lang/Object;");
        int count = ((IntegerValue) list.invokeMethod(thread, size, List.of(), flags)).value();
        for (int i = 0; i < count; i++) {
            ObjectReference connection = (ObjectReference) list.invokeMethod(thread, get, List.of(vm.mirrorOf(i)), flags);
            if (!packetListener.isEmpty()) {
                Method getListener = ((ClassType) connection.referenceType()).concreteMethodByName("getPacketListener", "()Lnet/minecraft/network/PacketListener;");
                ObjectReference current = (ObjectReference) connection.invokeMethod(thread, getListener, List.of(), flags);
                if (current == null || !current.referenceType().name().equals(packetListener)) continue;
            }
            Method send = ((ClassType) connection.referenceType()).concreteMethodByName("send", "(Lnet/minecraft/network/protocol/Packet;)V");
            connection.invokeMethod(thread, send, List.of(packet), flags);
        }
    }
}
`
