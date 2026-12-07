import com.crystaldecisions.sdk.occa.report.application.*;
import com.crystaldecisions.sdk.occa.report.exportoptions.*;
import java.io.*;
/** Batch reference export for migration tests only; never used by delivered HTML. */
public class CrystalReference {
 public static void main(String[] args) throws Exception {
  File out=new File(args[1]);out.mkdirs();
  for(File file:new File(args[0]).listFiles((d,n)->n.endsWith(".rpt"))) {
   ReportClientDocument r=ReportClientDocument.openReport(file);
   CrystalProbe.populate(r.getDatabaseController());
   for(String name:r.getSubreportController().getSubreportNames())CrystalProbe.populate(r.getSubreportController().getSubreport(name).getDatabaseController());
   try(OutputStream s=new FileOutputStream(new File(out,file.getName().replace(".rpt",".pdf")))){r.getPrintOutputController().export(ReportExportFormat.PDF,s);}
   r.close();System.out.println("EXPORTED "+file.getName());
  }
 }
}
