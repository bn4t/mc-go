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
}
`
