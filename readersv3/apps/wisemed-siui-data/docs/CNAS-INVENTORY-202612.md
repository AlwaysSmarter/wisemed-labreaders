# Inventar structural CNAS — decembrie 2026

Inventar obținut din XML-urile locale. Coloanele arată prezența în sursă, inclusiv date istorice. Atributele sunt cele ale primului rând observat, nu o schemă XSD exhaustivă.

| Tip | CLIN | PARA | SPT | SICK | MED | Atribute observate |
|---|---|---|---|---|---|---|
| ATC | ✓ | — | ✓ | — | — | code, description, validFrom |
| ActiveSubstance | ✓ | — | ✓ | — | — | code, validFrom |
| CardException | — | — | ✓ | — | — | code, description, validFrom |
| ChronicDisease | ✓ | — | ✓ | — | — | category, code, description, orderNo, validFrom, validTo |
| ChronicDiseasesCategory | ✓ | — | ✓ | — | — | code, description, validFrom |
| Cim10 | ✓ | — | ✓ | — | — | code, entityLevel, name, parentCode |
| Citizenship | — | — | ✓ | — | — | code, description |
| City | ✓ | ✓ | ✓ | ✓ | — | cityType, code, district, name |
| CityType | ✓ | ✓ | ✓ | ✓ | — | code, name, urbanFlag |
| ClinSrvGrpSpecialty | ✓ | — | ✓ | — | — | serviceGroup, specialty, validFrom |
| ClinSrvMedPack | ✓ | — | ✓ | — | — | medSrvPack, points, pointsSrg, service, validFrom, valueLei |
| ClinicService | ✓ | — | ✓ | — | — | code, isConnectedService, isExam, name, opRoom, serviceGroup, validFrom |
| ClinicServiceGroup | ✓ | — | ✓ | — | — | code, description, validFrom |
| CnasAgreement | ✓ | ✓ | ✓ | ✓ | — | countryCode, validFrom |
| Concentration | ✓ | — | ✓ | — | — | concentration, validFrom |
| CopaymentListActiveSubst | — | — | ✓ | — | — | aTC, activeSubstance, contractCv, copaymentListType, diseasecategory, needApproval, openCircuit, validFrom, validTo |
| CopaymentListDrug | ✓ | — | ✓ | — | — | classifInsulin, contractCv, copaymentListType, copaymentValue, copaymentValue90, diseaseCode, drug, hgAtc, hgDci, maxPrice, maxPriceUT, needApproval, needSpecialty, openCircuit, overValue, referencePrice, specialLaw, validFrom, validTo, wholeSalePrice |
| CopaymentListType | ✓ | — | ✓ | — | — | code, description, drugMaxNo, percent, validFrom, validTo |
| Country | ✓ | ✓ | ✓ | ✓ | — | code, name |
| CpmetLstTypePersState | ✓ | — | ✓ | — | — | copaymentListType, percent, personState, validFrom, validTo |
| CtrDocumentType | ✓ | ✓ | ✓ | — | — | code, name, validFrom |
| DailyService | ✓ | — | — | — | — | code, description, validFrom, validTo |
| DailySrvMedPack | ✓ | — | — | — | — | code, medSrvPack, tariff, validFrom, validTo |
| Degree | ✓ | ✓ | ✓ | — | — | code, description, extraPointsPercent, validFrom |
| DiseaseCategory | ✓ | ✓ | ✓ | ✓ | — | code, description, isAuctioned, isChronicDisease, validFrom |
| District | ✓ | ✓ | ✓ | ✓ | — | code, country, name |
| DocumentFormEu | ✓ | — | ✓ | — | — | formEuCateg, formEuCode, formEuDesc |
| Drug | ✓ | — | ✓ | — | — | activeSubstance, atc, code, company, concentration, country, hasBioEchiv, isBrand, isFractional, isNarcotic, isSpecial, name, pharmaceuticalForm, prescriptionMode, presentationMode, pricePerPackage, qtyPerPackage, validFrom, wholeSalePricePerPackage |
| EmergencyCriterion | — | — | ✓ | — | — | code, description, name, validFrom, validTo |
| EmplType | ✓ | ✓ | ✓ | — | — | code, name |
| EquipmentType | — | — | ✓ | — | — | code, name, validFrom |
| Error | ✓ | ✓ | ✓ | ✓ | — | code, text, validFrom |
| EuMember | ✓ | ✓ | ✓ | ✓ | — | countryCode, validFrom |
| Good | — | — | ✓ | — | — | code, name, validFrom |
| HealthDepartment | — | — | ✓ | — | — | FOCG, code, name, optimalDuration, type, validFrom, validTo |
| HealthDepartmentType | — | — | ✓ | — | — | code, description, validFrom |
| Holiday | — | — | ✓ | — | — | description, holiday |
| HospitalCase | — | — | ✓ | — | — | code, diagnosticCode, name, needsBI, type, validFrom, validTo |
| HospitalService | — | — | ✓ | — | — | code, name, validFrom, validTo |
| HospitalizedCategory | — | — | ✓ | — | — | code, description, tariff, validFrom |
| ICD10 | ✓ | ✓ | ✓ | ✓ | — | code, name, validFrom |
| Indicator | — | — | ✓ | — | — | code, hospitalSrv, name, paraSrv, type, validFrom |
| InfectoContagiousDisease | ✓ | — | ✓ | ✓ | — | code, description, validFrom |
| InfectoContagiousDiseaseWithIsolation | ✓ | — | ✓ | ✓ | — | code, description, validFrom |
| InsuranceHouse | ✓ | ✓ | ✓ | ✓ | ✓ | code, name, type, validFrom |
| InsuranceHouseType | ✓ | ✓ | ✓ | ✓ | ✓ | code, description |
| InternmentCriteria | — | — | ✓ | — | — | code, description, forInsuredPersons, requiresBI, validFrom |
| InvoiceItem | ✓ | ✓ | ✓ | — | — | code, contractType, description, providerCategory, validFrom |
| LabSrvMedPack | ✓ | ✓ | ✓ | — | — | medSrvPack, service, validFrom, validTo |
| LaboratoriesService | ✓ | ✓ | ✓ | — | — | code, formula, highLevel, inClinic, name, recByPC, serviceType, validFrom, validTo |
| MedSrvPack | ✓ | ✓ | ✓ | — | — | code, name, validFrom |
| MedicalDeviceCategory | — | — | ✓ | — | — | deviceCode, deviceName, grantType, leftRightDev, validFrom |
| MedicalDeviceType | — | — | ✓ | — | — | categCode, code, name, validFrom, validTo |
| MedicalFormType | ✓ | — | ✓ | — | — | code, name, validFrom, validTo |
| MedicalSupply | — | — | ✓ | — | — | code, description, validFrom, validTo |
| MedicoChirurgicalEmergency | ✓ | — | ✓ | ✓ | — | code, description, validFrom, validTo |
| NHP | ✓ | ✓ | ✓ | — | — | code, description, hasAmbulatoryBudget, hasDrugsBudget, hasGoodsBudget, hasHospitalBudget, programCode, validFrom, validTo |
| NHPCategory | — | — | ✓ | — | — | NHPCode, code, name, validFrom, validTo |
| NHP_DRUG | — | — | ✓ | — | — | code, nhp, type, validFrom, validTo |
| NHP_DRUG_TYPE | — | — | ✓ | — | — | code, description |
| NHP_INDICATOR | — | — | ✓ | — | — | allowCorrection, code, description, hasBudget, nhp, validFrom, validTo |
| OrgUnitReportingMapping | ✓ | — | ✓ | ✓ | — | appType, orgUnitCode, reportingCode, validFrom |
| PackageMode | — | — | ✓ | — | — | code, validFrom |
| PersonCategory | ✓ | ✓ | ✓ | — | — | canBeReported, code, definedByAge, description, isOptional, personState, priority, supportsOverlapping, validFrom |
| PersonFunction | ✓ | ✓ | ✓ | — | — | code, description, validFrom |
| PersonState | ✓ | ✓ | ✓ | — | — | code, description, validFrom |
| PersonType | ✓ | ✓ | ✓ | — | — | code, description, isForeign |
| PersonalIDCardType | ✓ | ✓ | ✓ | ✓ | — | category, code, name, validFrom |
| PharmaceuticalForm | ✓ | — | ✓ | — | — | code, validFrom |
| Physician | ✓ | ✓ | ✓ | — | ✓ | name, stencil, validFrom |
| PhysicianSpeciality | ✓ | ✓ | ✓ | — | ✓ | contractNo, contractType, insuranceHouse, physicianType, specialityCode, stencil, validFrom, validTo |
| PrescriptionType | ✓ | — | ✓ | — | — | code, description, forNarcotics, validFrom |
| Procedure | — | — | ✓ | — | — | blocCode, code, codeDRG, name, validFrom |
| RecService | ✓ | — | ✓ | — | — | code, name, serviceType, tariff, validFrom, validTo |
| RecServiceDetail | ✓ | — | ✓ | — | — | code, description, serviceCode, validFrom, validTo |
| Service | — | — | ✓ | — | — | code, isAssisted, isPaliativ, name, validFrom, validTo |
| SickLeaveIndemnization | ✓ | — | ✓ | ✓ | — | code, description, indemnizationGroup, isTaxable, mustHaveStage, percent, validFrom |
| SickLeaveIndemnizationsGroup | ✓ | — | ✓ | ✓ | — | code, description, validFrom |
| SpecialSituation | — | — | ✓ | — | — | code, description, validFrom |
| Speciality | ✓ | ✓ | ✓ | ✓ | ✓ | code, name, validFrom |
| StockPaperType | — | — | ✓ | — | — | code, description, mathSign, validFrom |
| StomSrvMedPack | — | — | ✓ | — | — | medSrvPack, service, validFrom, validTo |
| StomatologyService | — | — | ✓ | — | — | code, dentist, name, procentCompensare1, procentCompensare2, procentCompensare3, tariff, treatmentType, validFrom, validTo |
| Street | ✓ | ✓ | ✓ | ✓ | — | city_code, code, name, streetType |
| Street_Type | ✓ | ✓ | ✓ | ✓ | — | code, name |
| TherapeuticalSchema | ✓ | — | ✓ | — | — | code, description, diseaseCategory, formType, validFrom |
| ToothFace | — | — | ✓ | — | — | code, description |
| ToothMirror | — | — | ✓ | — | — | code, description, type |
| TreatmentDiscontinuationReason | ✓ | — | ✓ | — | — | code, description, validFrom |
