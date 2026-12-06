// Decompile every function in the current program to <outdir>/<program>.c
// Usage (headless): -postScript DecompileAll.java <outdir>
import ghidra.app.script.GhidraScript;
import ghidra.app.decompiler.*;
import ghidra.program.model.listing.*;
import java.io.*;

public class DecompileAll extends GhidraScript {
    @Override
    public void run() throws Exception {
        String[] args = getScriptArgs();
        File out = new File(args.length > 0 ? args[0] : ".", currentProgram.getName() + ".c");
        DecompInterface d = new DecompInterface();
        d.openProgram(currentProgram);
        int n = 0, fail = 0;
        try (PrintWriter w = new PrintWriter(new FileWriter(out))) {
            for (Function f : currentProgram.getFunctionManager().getFunctions(true)) {
                if (monitor.isCancelled()) break;
                if (f.isExternal() || f.isThunk()) continue;
                DecompileResults r = d.decompileFunction(f, 60, monitor);
                w.printf("// ==== %s @ %s%n", f.getName(true), f.getEntryPoint());
                if (r != null && r.decompileCompleted()) { w.println(r.getDecompiledFunction().getC()); n++; }
                else { w.println("// decompile failed"); fail++; }
            }
        }
        d.dispose();
        println("DecompileAll: " + n + " ok, " + fail + " failed -> " + out);
    }
}
