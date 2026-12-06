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

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestLowDiskWarningWireParity(t *testing.T) {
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
	const admin, moderator, guest = "DiskAdmin", "DiskModerator", "DiskGuest"
	ops := fmt.Sprintf(`[{"uuid":"%s","name":"%s","level":3},{"uuid":"%s","name":"%s","level":2}]`,
		server.DashUUID(server.OfflineUUID(admin)), admin, server.DashUUID(server.OfflineUUID(moderator)), moderator)
	base := os.Getenv("JAVA_TOOL_OPTIONS")
	t.Setenv("JAVA_TOOL_OPTIONS", fmt.Sprintf("%s -agentlib:jdwp=transport=dt_socket,server=y,suspend=n,address=127.0.0.1:%d", base, ports[1]))
	vanilla, stop := startVanillaCfgFiles(t, jar, ports[0], nil, map[string]string{"ops.json": ops})
	t.Setenv("JAVA_TOOL_OPTIONS", base)
	defer stop()
	var host *server.Server
	mcgo := startMcGoCfg(t, ports[2], func(s *server.Server) {
		host = s
		s.OpsRequired = true
		s.SetOpLevel(admin, 3)
		s.SetOpLevel(moderator, 2)
	})
	for _, target := range []struct{ name, addr string }{{"vanilla", vanilla}, {"mc-go", mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			adminPeer := openChatTestPeer(t, target.addr, admin)
			modPeer := openChatTestPeer(t, target.addr, moderator)
			guestPeer := openChatTestPeer(t, target.addr, guest)
			if target.name == "vanilla" {
				triggerNativeLowDiskWarning(t, ports[1])
			} else {
				host.SendLowDiskSpaceWarning()
			}
			const id = 0x32
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			p, err := adminPeer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == id })
			cancel()
			if err != nil || len(p.Data) != 0 {
				t.Fatalf("admin warning %#x body %x: %v", p.ID, p.Data, err)
			}
			for _, peer := range []*conformance.PlayClient{modPeer, guestPeer} {
				for _, p := range capturePlayCommand(t, peer, "list", id) {
					if p.ID == id {
						t.Fatalf("unexpected warning to %s: %x", peer.Username(), p.Data)
					}
				}
			}
		})
	}
}

// The driver invokes the official server's warning method on its own thread
// over a loopback debugger, so the fixture does not have to fill a disk.
func triggerNativeLowDiskWarning(t *testing.T, debugPort int) {
	t.Helper()
	driver := filepath.Join(t.TempDir(), "InvokeWarning.java")
	if err := os.WriteFile(driver, []byte(invokeNativeLowDiskWarning), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "java", "--add-modules", "jdk.jdi", driver, strconv.Itoa(debugPort)).CombinedOutput()
	if err != nil {
		t.Fatalf("invoke dedicated server warning: %v\n%s", err, out)
	}
}

const invokeNativeLowDiskWarning = `
import com.sun.jdi.*;
import com.sun.jdi.connect.*;
import com.sun.jdi.event.*;
import com.sun.jdi.request.*;
import java.util.List;

class InvokeWarning {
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
                            Method warn = ((ClassType) server.referenceType()).concreteMethodByName("sendLowDiskSpaceWarning", "()V");
                            request.disable();
                            server.invokeMethod(m.thread(), warn, List.of(), ObjectReference.INVOKE_SINGLE_THREADED);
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
}
`
