import com.crystaldecisions.sdk.occa.report.application.*;
import com.crystaldecisions.sdk.occa.report.exportoptions.*;
import com.crystaldecisions.sdk.occa.report.data.*;
import java.io.*;
import javax.sql.rowset.*;
import java.sql.Types;
public class CrystalProbe {
 public static void main(String[] args) throws Exception {
  ReportClientDocument r=ReportClientDocument.openReport(new File(args[0]));
  System.out.println("OPENED "+r.displayName());
  populate(r.getDatabaseController());
  for(String name:r.getSubreportController().getSubreportNames()) populate(r.getSubreportController().getSubreport(name).getDatabaseController());
  try(OutputStream out=new FileOutputStream(args[1])){r.getPrintOutputController().export(ReportExportFormat.PDF,out);}
  r.close();
 }
 static void populate(DatabaseController controller) throws Exception {
  Tables ts=controller.getDatabase().getTables();
  java.util.List<ITable> tables=new java.util.ArrayList<>();for(int i=0;i<ts.size();i++)tables.add(ts.getTable(i));
  for(ITable t:tables){System.out.println("TABLE "+t.getName()+" alias "+t.getAlias());Fields fs=t.getDataFields();for(int j=0;j<fs.size();j++)System.out.println(fs.getField(j).getName()+" "+fs.getField(j).getType());
   CachedRowSet rows=RowSetProvider.newFactory().createCachedRowSet();RowSetMetaDataImpl md=new RowSetMetaDataImpl();md.setColumnCount(fs.size());
   for(int j=0;j<fs.size();j++){String type=fs.getField(j).getType().toString();int sql= type.endsWith("boolean")?Types.BOOLEAN:type.endsWith("long")?Types.DOUBLE:type.endsWith("decimal")?Types.DECIMAL:type.endsWith("dateTime")?Types.TIMESTAMP:Types.VARCHAR;md.setColumnName(j+1,fs.getField(j).getName());md.setColumnLabel(j+1,fs.getField(j).getName());md.setColumnType(j+1,sql);}
   rows.setMetaData(md);rows.moveToInsertRow();for(int j=1;j<=fs.size();j++){switch(md.getColumnType(j)){case Types.BOOLEAN:rows.updateBoolean(j,false);break;case Types.DOUBLE:rows.updateDouble(j,1);break;case Types.DECIMAL:rows.updateBigDecimal(j,java.math.BigDecimal.ONE);break;case Types.TIMESTAMP:rows.updateTimestamp(j,java.sql.Timestamp.valueOf("2026-12-07 00:00:00"));break;default:rows.updateString(j,"00000000000000000000000000000000");}}rows.insertRow();rows.moveToCurrentRow();rows.beforeFirst();
   controller.setDataSource(rows,t.getName(),t.getAlias());
  }

 }

}
