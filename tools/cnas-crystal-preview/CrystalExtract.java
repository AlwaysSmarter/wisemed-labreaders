import com.crystaldecisions.sdk.occa.report.application.*;
import com.crystaldecisions.xml.serialization.*;
import java.io.*;
/** One-time migration tool. The generated HTML renderer never loads Crystal. */
public class CrystalExtract {
 static void save(IXMLSerializable doc, File out) throws Exception {
  try(OutputStream stream=new FileOutputStream(out)) {
   SaveOption options=new SaveOption(); options.setSkipWritingIdenticalObject(false);
   XMLWriter writer=new XMLWriter(stream,options);writer.writeStartDocument();doc.save(writer,new XMLSerializationContext());writer.flush();
  }
 }
 public static void main(String[] args) throws Exception {
  File dir=new File(args[1]);dir.mkdirs();
  for(File file:new File(args[0]).listFiles((d,n)->n.endsWith(".rpt"))) {
   ReportClientDocument r=ReportClientDocument.openReport(file);
   String stem=file.getName().replace(".rpt","");
   save((IXMLSerializable)r.getReportDefController().getReportDefinition(),new File(dir,stem+".xml"));
   save((IXMLSerializable)r.getReportOptions(),new File(dir,stem+".options.xml"));
   save((IXMLSerializable)r.getDatabase(),new File(dir,stem+".database.xml"));
   save((IXMLSerializable)r.getDataDefinition(),new File(dir,stem+".data.xml"));
   save((IXMLSerializable)r.getReportDocument().getPrintOptions(),new File(dir,stem+".print.xml"));
   for(String name:r.getSubreportController().getSubreportNames()) {
    save((IXMLSerializable)r.getSubreportController().getSubreport(name).getReportDefController().getReportDefinition(),new File(dir,stem+"--"+name.replaceAll("[^A-Za-z0-9._-]","_")+".xml"));
    save((IXMLSerializable)r.getSubreportController().getSubreport(name).getDataDefController().getDataDefinition(),new File(dir,stem+"--"+name.replaceAll("[^A-Za-z0-9._-]","_")+".data.xml"));
   }
   System.out.println(stem);r.close();
  }
 }
}
